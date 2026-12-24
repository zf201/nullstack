package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	appdb "example.com/app/db"
	"example.com/app/internal/platform/db"
)

// A migration runs only once, so an edit after that never reaches the local
// database. To notice, these commands remember what each file said when it was
// applied. That is in a table of the local database, and not in a file, because it
// is true for that database only: it goes away with it, and folders that share the
// database share it too. The app itself never makes this table.

// devTable makes it. Number 0 stands for the sample data.
const devTable = "CREATE TABLE IF NOT EXISTS null_dev_migrations (version bigint PRIMARY KEY, name text NOT NULL, sum text NOT NULL)"

// migrations are the files, by their number as goose knows them.
type migrations struct {
	versions    []int64
	names, sums []string
}

// sqlParts are, in this order: what is quoted, what is a comment or space, words,
// and single characters.
var sqlParts = regexp.MustCompile(`(?s)([eE]'(?:\\.|[^'\\])*'|'[^']*'|"[^"]*"|\$\w*\$.*?\$\w*\$)|(--[^\n]*|/\*.*?\*/|\s+)|[\pL\w]+|.`)

func readMigrations(fsys fs.FS) (found migrations, err error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return found, err
	}
	for _, name := range names {
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return found, err
		}
		number, _, _ := strings.Cut(name, "_")
		version, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			continue // goose does not take it either
		}
		// Only what reaches the database, however it is laid out.
		hash := sha256.New()
		for _, part := range sqlParts.FindAllStringSubmatch(string(content), -1) {
			switch {
			case part[2] != "":
				continue
			case part[1] == "":
				part[0] = strings.ToLower(part[0])
			}
			fmt.Fprintln(hash, part[0])
		}
		found.versions = append(found.versions, version)
		found.names = append(found.names, name)
		found.sums = append(found.sums, hex.EncodeToString(hash.Sum(nil)))
	}
	return found, nil
}

// editedMigration is a file that says something else than what was applied under
// its number.
type editedMigration struct {
	Version       int64
	Applied, File string // the names
	Now           string `db:"-"` // the name of the applied file, if it has another number now
}

// compareMigrations returns those of files that differ from what was applied to
// the database at url. With remember it first notes those that are applied and not
// noted yet; without, it changes nothing, and fails if nothing was ever noted.
func compareMigrations(ctx context.Context, url string, files migrations, remember bool) ([]editedMigration, error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	if remember {
		_, err := pool.Exec(ctx, devTable)
		if err != nil {
			return nil, err
		}
		_, err = pool.Exec(ctx, `INSERT INTO null_dev_migrations
			SELECT * FROM unnest($1::bigint[], $2::text[], $3::text[]) AS file (version, name, sum)
			WHERE version IN (SELECT version_id FROM goose_db_version WHERE is_applied)
			ON CONFLICT DO NOTHING`, files.versions, files.names, files.sums)
		if err != nil {
			return nil, err
		}
	}
	rows, _ := pool.Query(ctx, `SELECT version, applied.name, file.name
		FROM null_dev_migrations AS applied
		JOIN unnest($1::bigint[], $2::text[], $3::text[]) AS file (version, name, sum) USING (version)
		WHERE applied.sum <> file.sum ORDER BY version`, files.versions, files.names, files.sums)
	edited, err := pgx.CollectRows(rows, pgx.RowToStructByPos[editedMigration]) // also returns the error of Query
	for i, e := range edited {
		_, title, _ := strings.Cut(e.Applied, "_")
		for _, name := range files.names {
			if _, other, _ := strings.Cut(name, "_"); other == title && name != e.File {
				edited[i].Now = name
			}
		}
	}
	return edited, err
}

// warnEdited says which files were edited after they had been applied. It only
// helps, so it is silent if it cannot tell.
func warnEdited(ctx context.Context, out io.Writer, url string, files migrations, remember bool) {
	if edited, err := compareMigrations(ctx, url, files, remember); err == nil {
		sayEdited(out, edited)
	}
}

func sayEdited(out io.Writer, edited []editedMigration) {
	const orReset = ", or start over with null db reset, which deletes all local data"
	for _, e := range edited {
		f := finding{
			warn, "migrations", e.File + " changed after it was applied to the local database, which stays as it was",
			"to keep your data, undo the edit and add another migration" + orReset,
		}
		if e.Applied != e.File {
			f.text = fmt.Sprintf("the local database has %s as number %d, and this branch %s", e.Applied, e.Version, e.File)
			f.fix = "to keep your data, go back to the branch with " + e.Applied + orReset
			if e.Now != "" {
				f.fix = e.Applied + " is " + e.Now + " now; start over with null db reset, which deletes all local data"
			}
		}
		f.write(out)
	}
}

// warnEditedLocally is for null check: its tests make their own databases from the
// files, so they pass although the app fails on the local one.
func warnEditedLocally(ctx context.Context, out io.Writer) {
	settings := findSettings()
	if d := findDatabase(ctx, settings); d.problem != "" {
		return
	}
	if files, err := readMigrations(appdb.Migrations); err == nil {
		warnEdited(ctx, out, settings.getenv("DATABASE_URL"), files, false)
	}
}
