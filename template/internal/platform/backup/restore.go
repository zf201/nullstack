package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/s3"
	"example.com/app/internal/settings"
)

// This part needs the private key, so it runs on a person's computer, never on the
// server.

// ParsePrivateKeys reads the private keys, with spaces between them. A new key has to
// be used with the old one for as long as there are backups for that.
func ParsePrivateKeys(keys string) (all []age.Identity, err error) {
	for _, key := range strings.Fields(keys) {
		parsed, err := age.ParseIdentities(strings.NewReader(key))
		if err != nil {
			return nil, errors.New("must be a private key that null backup keygen made, which starts with AGE-SECRET-KEY-") // without the key
		}
		all = append(all, parsed...)
	}
	return all, nil
}

// Read opens a backup and decrypts it while it is read: what a pg_restore understands. A
// backup that is damaged or was cut off gives an error, but often only near its end.
func Read(ctx context.Context, storage *s3.Client, name string, keys []age.Identity) (io.ReadCloser, error) {
	file, err := storage.Get(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	plain, err := age.Decrypt(file, keys...)
	if err == nil {
		return &opened{name, plain, file}, nil
	}
	file.Close()
	if _, wrong := errors.AsType[*age.NoIdentityMatchError](err); wrong {
		return nil, fmt.Errorf("%s was made for another key than the private key here", name)
	}
	return nil, fmt.Errorf("%s cannot be decrypted: %w", name, err)
}

// opened is the plain backup, whose errors say what they mean.
type opened struct {
	name string
	io.Reader
	io.Closer
}

func (o *opened) Read(p []byte) (int, error) {
	n, err := o.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%s is damaged, or was cut off on its way: %w", o.name, err)
	}
	return n, err
}

// Restore loads a backup into an empty database with the command, which has to be a
// pg_restore that reads standard input and is all or nothing. The plain backup is
// never on the disk.
func Restore(ctx context.Context, storage *s3.Client, name string, keys []age.Identity, cmd *exec.Cmd) error {
	plain, err := Read(ctx, storage, name, keys)
	if err != nil {
		return err
	}
	defer plain.Close()

	source := &failingReader{r: plain}
	said := &tail{}
	cmd.Stderr = said
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("pg_restore failed: %w", err)
	}
	_, _ = io.Copy(stdin, source) // ends early if pg_restore does; source keeps its own error
	stdin.Close()
	if err = cmd.Wait(); err == nil {
		_, _ = io.Copy(io.Discard, source) // what pg_restore did not need has to be right too
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case source.err != nil: // which is why pg_restore failed, if it did
		return source.err
	case err != nil && strings.Contains(said.String(), "unsupported version"):
		return fmt.Errorf("%s was made by a newer pg_dump than the Postgres here can read: use the version of the server "+
			"for the image in compose.yaml, or the one of its pg_dump if that is newer (%s)", name, said)
	case err != nil:
		return fmt.Errorf("pg_restore failed: %w: %s", err, said)
	}
	return nil
}

// RestoreCommand returns the command for Restore into the local database at url: the
// pg_restore in the server's container, where a file made to harm it can do the least.
// Without a container it is the one in PATH, if that has the version of the server: a
// newer one can write SQL that the server does not know.
func RestoreCommand(ctx context.Context, url string) (*exec.Cmd, error) {
	local, err := db.ParseLocal(url)
	if err != nil {
		return nil, err
	}
	server, err := db.ServerVersion(ctx, url)
	if err != nil {
		return nil, err
	}
	args := []string{"--single-transaction", "--no-owner", "--no-privileges", "--no-comments", "--dbname=" + local.Name}
	id, notFound := local.Container(ctx)
	if notFound == nil {
		args = append([]string{"exec", "--interactive", id, "pg_restore", "--username=" + local.User}, args...)
		return exec.CommandContext(ctx, "docker", args...), nil
	}
	if path, err := exec.LookPath("pg_restore"); err == nil {
		if version, err := ProgramVersion(ctx, path); err == nil && db.Major(version) == db.Major(server) {
			cmd := exec.CommandContext(ctx, path, append(args, "--no-password")...)
			cmd.Env, err = db.ToolEnvironment(os.Environ(), url)
			return cmd, err
		}
	}
	return nil, fmt.Errorf("restoring needs a database in Docker, or the pg_restore of Postgres %d in PATH: %w", db.Major(server), notFound)
}

// failingReader keeps the error of a source, which a program that reads it does not
// see.
type failingReader struct {
	r   io.Reader
	err error
}

func (f *failingReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		f.err = err
	}
	return n, err
}

// FindTables lets who uses the restored database at url find the tables of the app. On the
// server they can be in a schema with the name of the user there, or in one that the address
// there names. Postgres does not look into that here, and the app would make new ones.
func FindTables(ctx context.Context, url string) error {
	tables, err := Tables(ctx, url)
	if err != nil {
		return err
	}
	own, found := OwnTables(tables)
	if !found {
		return nil
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	var right bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT DISTINCT FROM to_regclass($2)", own+migrationsTable, migrationsTable).Scan(&right); err != nil || right {
		return err
	}
	path := "public"
	if own != "" {
		path = strings.TrimSuffix(own, ".") + ", public" // Postgres has quoted it
	}
	_, err = pool.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{pool.Config().ConnConfig.Database}.Sanitize()+" SET search_path TO "+path)
	return err
}

const migrationsTable = "goose_db_version"

// OwnTables returns what stands before the names of the app's own tables in a restored
// backup: nothing for the schema public, or a schema and a dot. It is false if there are no
// migrations. Another app can have had its tables in the same database, so it takes the
// schema with the most tables of settings.BackupWithoutRows, and of those the one that lacks
// their rows, as the backup leaves out only its own.
func OwnTables(tables []Table) (prefix string, found bool) {
	rows := map[string]int64{}
	for _, t := range tables {
		rows[t.Name] = t.Rows
	}
	var best [4]int
	for _, t := range tables {
		before, ok := strings.CutSuffix(t.Name, migrationsTable)
		if !ok || t.Rows == 0 || before != "" && !strings.HasSuffix(before, ".") {
			continue
		}
		score := [4]int{1} // more than nothing
		for _, name := range settings.BackupWithoutRows {
			if n, ok := rows[before+name]; ok {
				score[1]++
				if n > 0 {
					score[2]--
				}
			}
		}
		if before == "" {
			score[3] = 1
		}
		if slices.Compare(score[:], best[:]) > 0 {
			prefix, best = before, score
		}
	}
	return prefix, best[0] > 0
}

// DropJobs deletes the jobs in the restored database at url: those that were waiting when
// the backup was made may be done long ago.
func DropJobs(ctx context.Context, url string) error {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, "TRUNCATE river_job")
	return err
}

// Table is one that a database has.
type Table struct {
	Name string
	Rows int64
}

// Tables counts the rows of all tables of the database at url, sorted by name.
func Tables(ctx context.Context, url string) (all []Table, err error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	// Always with the schema: the search path of the database can lead to another table.
	rows, _ := pool.Query(ctx, `SELECT quote_ident(schemaname) || '.' || quote_ident(tablename)
		FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')`)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SET statement_timeout = 0"); err != nil { // a large table takes long to count
		return nil, err
	}
	for _, name := range names {
		t := Table{Name: strings.TrimPrefix(name, "public.")}
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+name).Scan(&t.Rows); err != nil { // the name is quoted by Postgres
			return nil, err
		}
		all = append(all, t)
	}
	slices.SortFunc(all, func(a, b Table) int { return strings.Compare(a.Name, b.Name) })
	return all, nil
}
