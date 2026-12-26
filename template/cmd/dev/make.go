package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// newMigration is not valid SQL until <table> is replaced: null dev applies a file
// as soon as it is there, and never again.
const newMigration = `-- +goose Up
-- During a deploy the old version of the app runs on the new tables: add first,
-- and remove or rename in a later release. A new required column needs a default.
CREATE TABLE <table> (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now()
);
`

var migrationName = regexp.MustCompile(`^[a-z0-9]+(_[a-z0-9]+)*$`)

// makeMigration does not run null gen, because the file is not finished yet.
func makeMigration(_ context.Context, t *tool, args []string) error {
	name := strings.NewReplacer(" ", "_", "-", "_").Replace(strings.ToLower(strings.Join(args, "")))
	if !migrationName.MatchString(name) {
		return errors.New("a migration needs a name of letters a-z, digits and _, such as: null make migration customer_phone")
	}
	path := nextMigration(name)
	if err := createFile(path, []byte(newMigration), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(t.out, "%s\nIt fails until you replace <table>, or all of its SQL. Then run: null gen\n", path)
	return nil
}

// nextMigration returns the path for a new migration.
func nextMigration(name string) string {
	const dir = "db/migrations"
	existing, _ := filepath.Glob(dir + "/*.sql") // fails only for a wrong pattern
	last := 0
	for _, file := range existing {
		number, _, _ := strings.Cut(filepath.Base(file), "_")
		if n, err := strconv.Atoi(number); err == nil {
			last = max(last, n)
		}
	}
	return fmt.Sprintf("%s/%05d_%s.sql", dir, last+1, name)
}
