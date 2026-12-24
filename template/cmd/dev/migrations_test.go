package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestEditedMigrationIsNoticed(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	testkit.Exec(t, pool, "CREATE TABLE goose_db_version (version_id bigint, is_applied boolean)")
	testkit.Exec(t, pool, "INSERT INTO goose_db_version VALUES (0, true), (1, true), (2, true)")

	const second = "-- +goose Up\nCREATE TABLE b (\n    x int\n);\n"
	files := func(second string) migrations {
		found, err := readMigrations(fstest.MapFS{
			"00001_a.sql": {Data: []byte("-- +goose Up\n")},
			"00002_b.sql": {Data: []byte(second)},
			"00003_c.sql": {Data: []byte("-- +goose Up\n")}, // not applied
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if edited, err := editedMigrations(t.Context(), url, files("before anything was remembered")); err != nil || len(edited) != 0 {
		t.Errorf("edited = %q, %v; want none, because nothing is known yet", edited, err)
	}
	for range 2 { // a second time changes nothing
		if err := rememberMigrations(t.Context(), url, files(second)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, content string
		edited        bool
	}{
		{"nothing", second, false},
		{"a comment and spaces", "-- +goose Up\n\n-- The table.\nCREATE TABLE b (\n\tx  int\n);", false},
		{"a column", "-- +goose Up\nCREATE TABLE b (x int, y int);\n", true},
	} {
		// What was applied stays what it was, however often a command looks.
		if err := rememberMigrations(t.Context(), url, files(c.content)); err != nil {
			t.Fatal(err)
		}
		edited, err := editedMigrations(t.Context(), url, files(c.content))
		if err != nil || slices.Contains(edited, "00002_b.sql") != c.edited || len(edited) > 1 {
			t.Errorf("%s: edited = %q, %v; want 00002_b.sql: %t", c.name, edited, err, c.edited)
		}
	}

	testkit.Exec(t, pool, "INSERT INTO goose_db_version VALUES (3, true)")
	if err := rememberMigrations(t.Context(), url, files(second)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM null_dev_migrations").Scan(&n); err != nil || n != 3 {
		t.Errorf("remembers %d migrations, %v; want also the one that was applied later", n, err)
	}
}

func TestMigrateSaysWhatWasEdited(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	root := t.TempDir()
	if code, stdout, stderr := runIn(t, root, "db", "migrate"); code != 0 || strings.Contains(stdout, "changed after") {
		t.Fatalf("migrate = %d, %q, %q; want 0 and no warning", code, stdout, stderr)
	}
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// As if another version of the file had been applied.
	testkit.Exec(t, pool, "UPDATE null_dev_migrations SET sum = 'x' WHERE version = 1")
	code, stdout, stderr := runIn(t, root, "db", "migrate")
	if code != 0 || !strings.Contains(stdout, "00001_base.sql changed after it was applied") || !strings.Contains(stdout, "null db reset --yes") {
		t.Errorf("migrate = %d, %q, %q; want 0, the file and the command that repairs it", code, stdout, stderr)
	}
	var out strings.Builder
	warnEdited(t.Context(), &out)
	if !strings.Contains(out.String(), "00001_base.sql") {
		t.Errorf("check says %q, want the edited file too", out.String())
	}

	if code, stdout, _ := runIn(t, root, "db", "reset", "--yes"); code != 0 || strings.Contains(stdout, "changed after") {
		t.Errorf("reset = %d, %q; want it repaired", code, stdout)
	}
	setEnv(t, "DATABASE_URL", "postgres://app:app@127.0.0.1:1/app")
	out.Reset()
	if warnEdited(t.Context(), &out); out.Len() > 0 {
		t.Errorf("without a database check says %q, want nothing", out.String())
	}
}

func TestProductionIsNotMarked(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	t.Setenv("ENV", "production")
	t.Setenv("BASE_URL", "https://app.example.com")
	if code, _, stderr := runIn(t, t.TempDir(), "db", "migrate"); code != 0 {
		t.Fatalf("migrate = %d, %s", code, stderr)
	}
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(t.Context(), "SELECT * FROM null_dev_migrations"); err == nil || errors.Is(err, t.Context().Err()) {
		t.Errorf("error = %v, want no such table", err)
	}
}
