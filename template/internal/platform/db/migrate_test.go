package db_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	appdb "example.com/app/db"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

var quiet = log.New(io.Discard)

func files(contents ...string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for i, content := range contents {
		name := []string{"00001_first.sql", "00002_second.sql"}[i]
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return fsys
}

func open(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var exists bool
	err := pool.QueryRow(context.Background(), "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists)
	if err != nil {
		t.Fatal(err)
	}
	return exists
}

// appFiles returns the names of the app's own migrations.
func appFiles(t *testing.T) []string {
	t.Helper()
	names, err := fs.Glob(appdb.Migrations, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	return names
}

func TestMigrateListsWhatIsPending(t *testing.T) {
	ctx := context.Background()
	url := testkit.EmptyDatabase(t)

	pending, err := db.Pending(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if want := append(appFiles(t), "river 001"); len(pending) < len(want) || !slices.Equal(pending[:len(want)], want) {
		t.Fatalf("Pending = %q, want the app's files and then River's migrations", pending)
	}
	if tableExists(t, open(t, url), "goose_db_version") {
		t.Error("Pending made a table, but it must only look")
	}

	applied, err := db.Migrate(ctx, url, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, pending) {
		t.Errorf("Migrate applied %q, want %q", applied, pending)
	}

	if pending, err = db.Pending(ctx, url); err != nil || len(pending) != 0 {
		t.Errorf("Pending after Migrate = %q, %v; want nothing", pending, err)
	}
	if applied, err = db.Migrate(ctx, url, quiet); err != nil || len(applied) != 0 {
		t.Errorf("second Migrate = %q, %v; want nothing", applied, err)
	}
}

// An app in a schema of its own can see the table of another one in public.
func TestPendingLooksOnlyInItsOwnSchema(t *testing.T) {
	ctx := context.Background()
	url := testkit.EmptyDatabase(t)
	if _, err := db.Migrate(ctx, url, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, url).Exec(ctx, "CREATE SCHEMA own"); err != nil {
		t.Fatal(err)
	}
	address, err := neturl.Parse(url)
	if err != nil {
		t.Fatal(err)
	}
	query := address.Query()
	query.Set("search_path", "own,public")
	address.RawQuery = query.Encode()
	pool := open(t, address.String())
	pending, err := db.PendingApp(ctx, pool)
	if err != nil || !slices.Equal(pending, appFiles(t)) {
		t.Errorf("PendingApp = %q, %v; want every file of the app", pending, err)
	}
	if tableExists(t, pool, "own.goose_db_version") {
		t.Error("PendingApp made a table, but it must only look")
	}
}

func TestMigrateTwiceAtOnce(t *testing.T) {
	ctx := context.Background()
	url := testkit.EmptyDatabase(t)

	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			if _, err := db.Migrate(ctx, url, quiet); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()

	pool := open(t, url)
	var versions, rows int
	err := pool.QueryRow(ctx, "SELECT count(DISTINCT version_id), count(*) FROM goose_db_version").Scan(&versions, &rows)
	if err != nil {
		t.Fatal(err)
	}
	if versions != rows {
		t.Errorf("goose_db_version has %d rows for %d versions, want each once", rows, versions)
	}
	if !tableExists(t, pool, "river_job") {
		t.Error("table river_job is missing")
	}
}

// On an empty database goose's own retry can keep the two apart, so this one
// makes them meet on a slow migration.
func TestOnlyOneProcessMigratesAtATime(t *testing.T) {
	ctx := context.Background()
	url := testkit.EmptyDatabase(t)
	first := "-- +goose Up\nCREATE TABLE first (id int);"
	if _, err := db.MigrateFiles(ctx, url, files(first), quiet); err != nil {
		t.Fatal(err)
	}
	fsys := files(first, "-- +goose Up\nSELECT pg_sleep(0.3);\nCREATE TABLE second (id int);")

	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			if _, err := db.MigrateFiles(ctx, url, fsys, quiet); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
}

func TestFailedMigrationLeavesNothing(t *testing.T) {
	ctx := context.Background()
	url := testkit.EmptyDatabase(t)
	broken := files(
		"-- +goose Up\nCREATE TABLE first (id int);",
		"-- +goose Up\nCREATE TABLE second (id int);\nSELECT 1/0;",
	)

	applied, err := db.MigrateFiles(ctx, url, broken, quiet)
	if err == nil || !strings.Contains(err.Error(), "00002_second.sql") {
		t.Errorf("error = %v, want it to name 00002_second.sql", err)
	}
	if !slices.Equal(applied, []string{"00001_first.sql"}) {
		t.Errorf("applied = %q, want the first file only", applied)
	}
	pool := open(t, url)
	if !tableExists(t, pool, "first") {
		t.Error("table of the first migration is gone")
	}
	if tableExists(t, pool, "second") {
		t.Error("table of the failed migration stayed")
	}

	// A lock left behind would make this wait until the deadline.
	again, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := db.MigrateFiles(again, url, files("-- +goose Up\nSELECT 1;"), quiet); err != nil {
		t.Errorf("migrate after a failure: %v", err)
	}
}

func TestMigrateRefusesNoTransaction(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	fsys := files(
		"-- +goose Up\nCREATE TABLE first (id int);",
		"-- +goose no transaction\n-- +goose Up\nCREATE TABLE second (id int);",
	)

	_, err := db.MigrateFiles(context.Background(), url, fsys, quiet)
	if err == nil || !strings.Contains(err.Error(), "00002_second.sql") || !strings.Contains(err.Error(), "NO TRANSACTION") {
		t.Errorf("error = %v, want a refusal that names the file", err)
	}
	if tableExists(t, open(t, url), "first") {
		t.Error("a migration was applied before the refusal")
	}
}

func TestMigrateStopsWaitingForTheLock(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	holder, err := open(t, url).Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(context.Background(), "SELECT pg_advisory_lock($1)", db.MigrationLock); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := db.Migrate(ctx, url, quiet); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Migrate = %v, want it to give up with the context", err)
	}
}

func TestMigrationsHaveNoTimeLimitButGiveUpOnLocks(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	_, err := db.MigrateFiles(t.Context(), url, files(
		"-- +goose Up\nCREATE TABLE limits AS SELECT current_setting('statement_timeout') AS statement, current_setting('lock_timeout') AS lock;"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	var statement, lock string
	if err := open(t, url).QueryRow(t.Context(), "SELECT statement, lock FROM limits").Scan(&statement, &lock); err != nil {
		t.Fatal(err)
	}
	if statement != "0" || lock != "5s" {
		t.Errorf("statement_timeout = %s, lock_timeout = %s; want 0 and 5s", statement, lock)
	}
}

// While ALTER TABLE waits for a table, all others wait behind it.
func TestMigrationGivesUpOnATableInUse(t *testing.T) {
	t.Parallel() // it is slow
	url := testkit.EmptyDatabase(t)
	first := "-- +goose Up\nCREATE TABLE first (id int);"
	if _, err := db.MigrateFiles(t.Context(), url, files(first), quiet); err != nil {
		t.Fatal(err)
	}
	pool := open(t, url)
	user, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer user.Rollback(context.Background())
	if _, err := user.Exec(t.Context(), "SELECT * FROM first"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	fsys := files(first, "-- +goose Up\nALTER TABLE first ADD COLUMN name text;")
	_, err = db.MigrateFiles(ctx, url, fsys, quiet)
	if err == nil || !strings.Contains(err.Error(), "00002_second.sql") || !strings.Contains(err.Error(), "run migrate again") {
		t.Errorf("error = %v, want the file and what to do", err)
	}
	if err := user.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if applied, err := db.MigrateFiles(ctx, url, fsys, quiet); err != nil || len(applied) != 1 {
		t.Errorf("migrate again = %q, %v; want the second file", applied, err)
	}
}

// A migration may take long, and the next process has to wait for all of it.
func TestMigrationWaitsLongerForAnotherMigration(t *testing.T) {
	t.Parallel() // it is slow
	url := testkit.EmptyDatabase(t)
	holder, err := open(t, url).Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock($1)", db.MigrationLock); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), settings.DatabaseLockTimeout+time.Second)
	defer cancel()
	if _, err := db.Migrate(ctx, url, quiet); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Migrate = %v, want it to wait until the context ends", err)
	}
}

// River commits each of its versions alone, so the ones before a failure stay.
func TestFailedRiverMigrationReportsWhatStayed(t *testing.T) {
	ctx := context.Background()
	url := testkit.EmptyDatabase(t)
	pool := open(t, url)
	// River 004 creates this table.
	if _, err := pool.Exec(ctx, "CREATE TABLE river_queue (id int)"); err != nil {
		t.Fatal(err)
	}

	applied, err := db.Migrate(ctx, url, quiet)
	if err == nil || !strings.Contains(err.Error(), "version 004") {
		t.Errorf("error = %v, want it to name version 004", err)
	}
	want := append(appFiles(t), "river 001", "river 002", "river 003")
	if !slices.Equal(applied, want) {
		t.Errorf("applied = %q, want %q", applied, want)
	}

	if _, err := pool.Exec(ctx, "DROP TABLE river_queue"); err != nil {
		t.Fatal(err)
	}
	pending, err := db.Pending(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if applied, err = db.Migrate(ctx, url, quiet); err != nil || !slices.Equal(applied, pending) {
		t.Errorf("Migrate after the repair = %q, %v; want %q", applied, err, pending)
	}
	if len(pending) == 0 || pending[0] != "river 004" {
		t.Errorf("Pending after the failure = %q, want it to start at river 004", pending)
	}
}
