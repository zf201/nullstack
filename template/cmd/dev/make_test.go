package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/app/internal/platform/testkit"
)

func TestMakeMigration(t *testing.T) {
	root := t.TempDir()
	write(t, root, "db/migrations/00001_base.sql", "-- +goose Up\n")
	write(t, root, "db/migrations/00012_notes.sql", "-- +goose Up\n")
	write(t, root, "db/migrations/README.md", "")
	for _, c := range []struct{ name, file string }{
		{"customer_phone", "db/migrations/00013_customer_phone.sql"},
		{"Order lines-v2", "db/migrations/00014_order_lines_v2.sql"},
	} {
		code, stdout, stderr := runIn(t, root, "make", "migration", c.name)
		if code != 0 || !strings.HasPrefix(stdout, c.file+"\n") {
			t.Errorf("make migration %q = %d, %q, %q; want %s", c.name, code, stdout, stderr, c.file)
		}
		if got := read(t, root, c.file); !strings.HasPrefix(got, "-- +goose Up\n") || !strings.Contains(got, "gen_random_uuid()") {
			t.Errorf("%s = %q, want a start that follows the conventions", c.file, got)
		}
	}
	for _, args := range [][]string{{}, {""}, {"../x"}, {"a", "b"}, {"čaj"}} {
		if code, stdout, _ := runIn(t, root, append([]string{"make", "migration"}, args...)...); code == 0 {
			t.Errorf("make migration %q = 0, %q; want a refusal", args, stdout)
		}
	}
	if files, err := os.ReadDir("db/migrations"); err != nil || len(files) != 5 {
		t.Errorf("files = %v, %v; want only the two new ones", files, err)
	}
}

func TestCreateFileOverwritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a")
	if err := createFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := createFile(path, []byte("two"), 0o644); !errors.Is(err, os.ErrExist) || read(t, "/", path) != "one" {
		t.Errorf("error = %v, content %q; want the first file kept", err, read(t, "/", path))
	}
}

// null dev applies a file as soon as it is there. The start must not count as
// applied before somebody has written the migration.
func TestNewMigrationCannotBeAppliedAsItIs(t *testing.T) {
	pool := testkit.Database(t)
	if _, err := pool.Exec(t.Context(), newMigration); err == nil || !strings.Contains(err.Error(), "syntax error") {
		t.Errorf("error = %v, want a syntax error", err)
	}
	if _, err := pool.Exec(t.Context(), strings.ReplaceAll(newMigration, "<table>", "things")); err != nil {
		t.Errorf("error = %v once the name is filled in", err)
	}
}
