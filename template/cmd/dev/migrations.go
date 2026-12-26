package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/db"
)

// A migration runs only once, so an edit after that never reaches the local
// database. To notice, these commands remember what each file said when it was
// applied. That is in a table of the local database, and not in a file, because it
// is true for that database only: it goes away with it, and folders that share the
// database share it too. The app itself never makes this table.

// migrations are the files, by their number as goose knows them.
type migrations struct {
	versions    []int64
	names, sums []string
}

// sqlParts are, in this order: what is quoted, what is a comment or space, words,
// and single characters.
var sqlParts = regexp.MustCompile(`(?s)([eE]'(?:\\.|[^'\\])*'|'[^']*'|"[^"]*"|\$\w*\$.*?\$\w*\$)|(--[^\n]*|/\*.*?\*/|\s+)|[\pL\w]+|.`)

// readMigrations reads the files, and a sum of each. The sum leaves out comments,
// spaces and letter case outside of quotes, so that those can still be changed after a
// migration was applied.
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

// changedMigration is one that the database has, but not as the files have it.
type changedMigration struct {
	Version       int64
	Applied, File string // the names; File is empty if no file has the number
	Now           string // the name of the applied file, if it has another number now
}

// repeatedNumber finds files that goose refuses, whatever the database has.
func (m migrations) repeatedNumber() (found []finding) {
	for i, version := range m.versions {
		if first := slices.Index(m.versions, version); first < i {
			found = append(found, finding{
				problem, "migrations", m.names[first] + " and " + m.names[i] + " have the same number, so none can be applied",
				fmt.Sprintf("give one of them the next free number, %05d: the one that no server has yet", slices.Max(m.versions)+1),
			})
		}
	}
	return found
}

// askMigrations returns the names of those that the database does not have yet, and
// what people should know of them and the others. It changes nothing.
func askMigrations(ctx context.Context, url string, files migrations) (pending []string, changed []finding, err error) {
	if changed = files.repeatedNumber(); changed != nil {
		return nil, changed, nil
	}
	if pending, err = db.Pending(ctx, url); err != nil {
		return nil, nil, err
	}
	return pending, changedFindings(ctx, url, files, false), nil
}

// compareMigrations returns what was applied to the database at url and is another
// migration in files, or none, and the numbers of all that were applied. With remember
// it first notes those that are applied and not noted yet; without, it changes nothing.
func compareMigrations(ctx context.Context, url string, files migrations, remember bool) (changed []changedMigration, applied []int64, err error) {
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, nil, err
	}
	defer pool.Close()
	if remember {
		_, err := pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS null_dev_migrations (version bigint PRIMARY KEY, name text NOT NULL, sum text NOT NULL)")
		if err != nil {
			return nil, nil, err
		}
		_, err = pool.Exec(ctx, `INSERT INTO null_dev_migrations
			SELECT * FROM unnest($1::bigint[], $2::text[], $3::text[]) AS file (version, name, sum)
			WHERE version IN (SELECT version_id FROM goose_db_version WHERE is_applied)
			ON CONFLICT DO NOTHING`, files.versions, files.names, files.sums)
		if err != nil {
			return nil, nil, err
		}
	}
	var noted bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('null_dev_migrations') IS NOT NULL").Scan(&noted); err != nil {
		return nil, nil, err
	}
	query := "SELECT version_id, 'number ' || version_id, '' FROM goose_db_version WHERE is_applied AND version_id > 0 ORDER BY 1"
	if noted {
		query = `SELECT version_id, coalesce(name, 'number ' || version_id), coalesce(sum, '')
			FROM goose_db_version LEFT JOIN null_dev_migrations ON version = version_id
			WHERE is_applied AND version_id > 0 ORDER BY 1`
	}
	type row struct {
		Version   int64
		Name, Sum string
	}
	rows, _ := pool.Query(ctx, query)
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row]) // also returns the error of Query
	for _, a := range all {
		applied = append(applied, a.Version)
		c := changedMigration{Version: a.Version, Applied: a.Name}
		if i := slices.Index(files.versions, a.Version); i >= 0 {
			if a.Sum == "" || a.Sum == files.sums[i] {
				continue
			}
			c.File = files.names[i]
		}
		_, title, _ := strings.Cut(a.Name, "_")
		for i, file := range files.names {
			if _, other, _ := strings.Cut(file, "_"); other == title && files.sums[i] == a.Sum {
				c.Now = file
			}
		}
		changed = append(changed, c)
	}
	return changed, applied, err
}

// changedFindings is what people should know of migrations that changed after they had
// been applied. It only helps, so it finds nothing if it cannot tell.
func changedFindings(ctx context.Context, url string, files migrations, remember bool) (found []finding) {
	if found = files.repeatedNumber(); found != nil {
		return found
	}
	changed, applied, err := compareMigrations(ctx, url, files, remember)
	if err != nil {
		return nil
	}
	const reset = "start over with null db reset, which deletes all local data"
	var ahead []string
	for _, c := range changed {
		f := finding{mark: warn, what: "migrations"}
		if c.File != "" && c.File != c.Applied {
			f.text = fmt.Sprintf("the local database has %s as number %d, and this branch %s", c.Applied, c.Version, c.File)
		}
		switch {
		case c.Now != "":
			f.text = cmp.Or(f.text, "the local database has "+c.Applied+", which has another number in this branch")
			f.fix = c.Applied + " is " + c.Now + " now; " + reset
		case c.File == "":
			ahead = append(ahead, c.Applied)
			continue
		case c.File == c.Applied:
			f.text = c.File + " changed after it was applied to the local database, which stays as it was"
			f.fix = "to keep your data, undo the edit and add another migration, or " + reset
		default:
			f.fix = "to keep your data, go back to the branch with " + c.Applied + ", or " + reset
		}
		found = append(found, f)
	}
	if len(ahead) > 0 {
		names := some(ahead)
		found = append(found, finding{
			warn, "migrations", "the local database has " + names + ", which this branch does not",
			"to keep your data, go back to the branch that has " + names + ", or merge it; or " + reset,
		})
	}
	return append(found, outOfOrder(files, applied)...)
}

// outOfOrder finds files that goose refuses, because the database has one with a
// higher number.
func outOfOrder(files migrations, applied []int64) []finding {
	if len(applied) == 0 {
		return nil
	}
	last := slices.Max(applied)
	next := max(last, slices.Max(append(files.versions, 0)))
	var late, renames []string
	for i, version := range files.versions {
		if version < last && !slices.Contains(applied, version) {
			next++
			_, title, _ := strings.Cut(files.names[i], "_")
			late = append(late, files.names[i])
			renames = append(renames, fmt.Sprintf("%s to %05d_%s", files.names[i], next, title))
		}
	}
	if late == nil {
		return nil
	}
	newest := fmt.Sprintf("number %d", last)
	if i := slices.Index(files.versions, last); i >= 0 {
		newest = files.names[i]
	}
	are, came := "they are", "they came"
	if len(late) == 1 {
		are, came = "it is", "it came"
	}
	return []finding{{
		problem, "migrations", some(late) + " cannot be applied: the local database already has " + newest + ", and migrations only run in the order of their numbers",
		"if " + are + " only in your branch, and on no server yet, rename " + strings.Join(renames, ", ") +
			"; if " + came + " from another branch, start over with null db reset, which deletes all local data",
	}}
}

func warnChanged(ctx context.Context, out io.Writer, url string, files migrations, remember bool) {
	for _, f := range changedFindings(ctx, url, files, remember) {
		f.write(out)
	}
}

// warnChangedLocally is for null check: its tests make their own databases from the
// files, so they pass although the app fails on the local one.
func warnChangedLocally(ctx context.Context, out io.Writer) {
	for _, f := range findDatabase(ctx, findSettings()).changed {
		f.write(out)
	}
}
