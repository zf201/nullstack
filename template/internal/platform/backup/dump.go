package backup

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/settings"
)

// dump writes the encrypted database to w. It returns nil only if pg_dump has ended
// well and all of its output is written.
func (m *Maker) dump(ctx context.Context, w io.Writer) error {
	cmd, err := dumpCommand(ctx, m.databaseURL, m.config.PGDump)
	if err != nil {
		return err
	}
	return m.encrypt(w, func(encrypted io.Writer) error { return runDump(ctx, cmd, encrypted) })
}

// encrypt writes to w what write writes, for the public key. If write fails, what is in w
// cannot be decrypted to its end.
func (m *Maker) encrypt(w io.Writer, write func(io.Writer) error) error {
	to, err := recipient(m.config.PublicKey)
	if err != nil {
		return fmt.Errorf("the public key %w", err)
	}
	encrypted, err := age.Encrypt(w, to)
	if err != nil {
		return err
	}
	if err := write(encrypted); err != nil {
		return err
	}
	return encrypted.Close()
}

// dumpCommand prepares the pg_dump of the setting, or the one in PATH if that is empty,
// for the database.
func dumpCommand(ctx context.Context, databaseURL, setting string) (*exec.Cmd, error) {
	server, err := db.ServerVersion(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	program, _, err := FindPGDump(ctx, setting, server)
	if err != nil {
		return nil, err
	}
	env, err := db.ToolEnvironment(toolEnvironment(), databaseURL)
	if err != nil {
		return nil, err
	}
	// The lock is for a migration that runs at this moment.
	args := []string{"--format=custom", "--no-password", "--lock-wait-timeout=60s"}
	private, err := privateTables(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	for _, table := range private {
		args = append(args, "--exclude-table-data="+table)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second // then it is killed
	return cmd, nil
}

// privateTables returns the tables of settings.BackupWithoutRows with their schema, quoted so
// that pg_dump takes each as one name and not as a pattern. Another table can have the
// same name, and its rows must not be missing. So the database says which ones the app
// itself uses, and they count only beside its table of migrations: a private row too many in
// an encrypted backup does less harm than a missing one that nobody notices.
func privateTables(ctx context.Context, databaseURL string) ([]string, error) {
	pool, err := db.Open(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	rows, _ := pool.Query(ctx, `SELECT nspname::text, relname::text FROM unnest($1::text[]) AS name
		JOIN pg_class AS c ON c.oid = to_regclass(quote_ident(name)) JOIN pg_namespace AS n ON n.oid = relnamespace
		WHERE relnamespace = (SELECT relnamespace FROM pg_class WHERE oid = to_regclass('goose_db_version'))`, settings.BackupWithoutRows)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var schema, table string
		err := row.Scan(&schema, &table)
		return pgx.Identifier{schema, table}.Sanitize(), err
	})
}

// runDump writes what pg_dump says to w. It returns nil only if that is a whole backup.
func runDump(ctx context.Context, cmd *exec.Cmd, w io.Writer) error {
	out, said := &dumpWriter{w: w}, &tail{}
	cmd.Stderr = said
	// Not cmd.Stdout: from there WaitDelay cuts off what the upload has not yet taken
	// when pg_dump ends.
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("pg_dump failed: %w", err)
	}
	defer context.AfterFunc(ctx, func() { stdout.Close() })()
	_, copyErr := io.Copy(out, stdout)
	stdout.Close()
	err = cmd.Wait()
	switch {
	case out.failed != nil:
		return out.failed // such as a full disk, of which pg_dump only knows that nobody reads on
	case err != nil:
		return &dumpError{err, cmp.Or(said.String(), "it did not say why")}
	case copyErr != nil:
		return copyErr
	case !out.started():
		return errors.New("pg_dump ended well, but did not write a backup: is BACKUP_PG_DUMP another program?")
	}
	return nil
}

// dumpError is a pg_dump that failed, with what it said.
type dumpError struct {
	exit error
	said string
}

func (e *dumpError) Error() string { return fmt.Sprintf("pg_dump failed: %v: %s", e.exit, e.said) }

func (e *dumpError) Unwrap() error { return e.exit }

// aboutConnection finds what pg_dump says when it cannot connect, in the words of old and
// new versions. It then names the host, the user or the database.
var aboutConnection = regexp.MustCompile(`(?i)connection to |could not connect|host name|FATAL:`)

// withoutConnection gives an error of runDump without the values of DATABASE_URL, for a
// command whose output leaves the server.
func withoutConnection(err error) error {
	if e, ok := errors.AsType[*dumpError](err); ok && aboutConnection.MatchString(e.said) {
		return &dumpError{e.exit, "it lost its connection to the database, or got none"}
	}
	return err
}

// toolEnvironment is what a program of Postgres needs of the app's environment, which
// also has the app's secrets.
//
// LC_ALL=C makes it speak English on every server: aboutConnection knows no other language.
func toolEnvironment() []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name != "PATH" && name != "HOME" && !strings.HasPrefix(name, "PG")
	})
	return append(env, "LC_ALL=C")
}

// FindPGDump returns the pg_dump in PATH, or the one of the setting, and its version.
// One that is older than the server is an error, because it refuses to work.
func FindPGDump(ctx context.Context, setting, server string) (path, version string, err error) {
	path, err = exec.LookPath(cmp.Or(setting, "pg_dump"))
	switch {
	case err != nil && setting != "":
		return "", "", errors.New("BACKUP_PG_DUMP is not the path of a program that can be run")
	case err != nil:
		return "", "", fmt.Errorf("pg_dump is not in PATH: install the client programs of Postgres %d or newer, "+
			"or set BACKUP_PG_DUMP to the path of its pg_dump", db.Major(server))
	}
	if version, err = ProgramVersion(ctx, path); err != nil {
		return "", "", err
	}
	if db.Major(version) < db.Major(server) {
		return "", "", fmt.Errorf("pg_dump %s is older than the database server, which is Postgres %s: "+
			"set BACKUP_PG_DUMP to the path of a pg_dump %d or newer", version, server, db.Major(server))
	}
	return path, version, nil
}

var programVersion = regexp.MustCompile(`\(PostgreSQL\) (\d\S*)`)

// ProgramVersion returns the version of a program of Postgres, such as 13.23.
func ProgramVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = toolEnvironment()
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	found := programVersion.FindSubmatch(out)
	if err != nil || found == nil {
		return "", errors.New("pg_dump does not say its version: is BACKUP_PG_DUMP another program?")
	}
	return string(found[1]), nil
}

// magic is how each file starts that pg_dump writes in its custom format.
const magic = "PGDMP"

// dumpWriter keeps the start of what goes through it, and why it could not go on.
type dumpWriter struct {
	w      io.Writer
	start  []byte
	failed error
}

func (d *dumpWriter) Write(p []byte) (int, error) {
	if missing := len(magic) - len(d.start); missing > 0 {
		d.start = append(d.start, p[:min(missing, len(p))]...)
	}
	n, err := d.w.Write(p)
	if err != nil {
		d.failed = err
	}
	return n, err
}

func (d *dumpWriter) started() bool { return string(d.start) == magic }

// tail keeps the last lines that a program writes.
type tail struct{ content []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.content = append(t.content, p...)
	if more := len(t.content) - 2000; more > 0 {
		t.content = bytes.Clone(t.content[more:])
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.TrimSpace(strings.ToValidUTF8(string(t.content), "?")) }
