package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	appdb "example.com/app/db"
	"example.com/app/internal/platform/db"
)

// A migration runs only once, so an edit after that never reaches the local
// database. To notice, these commands remember what each file said when it was
// applied. That is in a table of the local database, and not in a file, because it
// is true for that database only: it goes away with it, and folders that share the
// database share it too. The app itself never makes this table.

// migrations are the files by their number, which is how goose knows them.
type migrations map[int64]migrationFile

type migrationFile struct{ name, sum string }

func readMigrations(fsys fs.FS) (migrations, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	found := migrations{}
	for _, name := range names {
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		// Comments, empty lines and indentation change nothing in the database.
		var said []string
		for line := range strings.Lines(string(content)) {
			if !strings.HasPrefix(strings.TrimSpace(line), "--") {
				said = append(said, strings.Fields(line)...)
			}
		}
		sum := sha256.Sum256([]byte(strings.Join(said, " ")))
		number, _, _ := strings.Cut(name, "_")
		if version, err := strconv.ParseInt(number, 10, 64); err == nil {
			found[version] = migrationFile{name, hex.EncodeToString(sum[:])}
		}
	}
	return found, nil
}

// rememberMigrations notes those of files that are applied to the database at url
// and not noted yet.
func rememberMigrations(ctx context.Context, url string, files migrations) error {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS null_dev_migrations (version bigint PRIMARY KEY, sum text NOT NULL)"); err != nil {
		return err
	}
	for version, file := range files {
		_, err := pool.Exec(ctx, `INSERT INTO null_dev_migrations
			SELECT $1, $2 WHERE EXISTS (SELECT FROM goose_db_version WHERE version_id = $1 AND is_applied)
			ON CONFLICT DO NOTHING`, version, file.sum)
		if err != nil {
			return err
		}
	}
	return nil
}

// editedMigrations returns the names of the files that say something else than
// what was applied to the database at url.
func editedMigrations(ctx context.Context, url string, files migrations) (edited []string, err error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	var noted bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('null_dev_migrations') IS NOT NULL").Scan(&noted); err != nil || !noted {
		return nil, err
	}
	for version, file := range files {
		var changed bool
		err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT FROM null_dev_migrations WHERE version = $1 AND sum <> $2)", version, file.sum).Scan(&changed)
		if err != nil {
			return nil, err
		}
		if changed {
			edited = append(edited, file.name)
		}
	}
	slices.Sort(edited)
	return edited, nil
}

// afterMigrating says which files were edited after they had been applied, and
// notes those that were applied now. It only helps, so it is silent if it fails.
func afterMigrating(ctx context.Context, out io.Writer, url string, files migrations) {
	if rememberMigrations(ctx, url, files) == nil {
		sayEdited(ctx, out, url, files)
	}
}

// warnEdited does the same without a change, for null check: its tests make their
// own databases from the files, so they pass although the app fails here.
func warnEdited(ctx context.Context, out io.Writer) {
	settings := findSettings()
	if d := findDatabase(ctx, settings); d.problem != "" {
		return
	}
	if files, err := readMigrations(appdb.Migrations); err == nil {
		sayEdited(ctx, out, settings.getenv("DATABASE_URL"), files)
	}
}

func sayEdited(ctx context.Context, out io.Writer, url string, files migrations) {
	edited, err := editedMigrations(ctx, url, files)
	if err != nil || len(edited) == 0 {
		return
	}
	finding{
		warn, "migrations",
		some(edited) + " changed after it was applied to the local database, which stays as it was",
		"null db reset --yes deletes all local data and applies it again; if it has been released, undo the edit and add a new migration",
	}.write(out)
}
