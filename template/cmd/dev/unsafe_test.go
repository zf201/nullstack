package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// unsafeLines returns where a migration is unsafe, and what is said of it.
func unsafeLines(t *testing.T, sql string) (lines []int, texts string) {
	t.Helper()
	found, err := unsafeMigrations(fstest.MapFS{"00007_x.sql": {Data: []byte(sql)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range found {
		lines = append(lines, u.line)
		texts += u.text + "\n"
	}
	return lines, texts
}

func TestUnsafeMigrations(t *testing.T) {
	for sql, want := range map[string]string{
		"DROP TABLE a":                                                                   "DROP TABLE a",
		"drop table if exists public.a cascade":                                          "DROP TABLE a",
		`DROP TABLE "Old Things"`:                                                        "Old Things",
		"DROP INDEX CONCURRENTLY a_key":                                                  "DROP INDEX a_key",
		"DROP MATERIALIZED VIEW a":                                                       "DROP MATERIALIZED VIEW a",
		"DROP FUNCTION f(int, text)":                                                     "DROP FUNCTION f",
		"DROP TRIGGER t ON a":                                                            "DROP TRIGGER t",
		"DROP OWNED BY app":                                                              "DROP OWNED",
		"DROP/* now */TABLE/**/a":                                                        "DROP TABLE a",
		"ALTER TABLE a DROP COLUMN b":                                                    "DROP COLUMN b of a",
		"ALTER TABLE a DROP b":                                                           "DROP b of a",
		"ALTER TABLE ONLY a DROP CONSTRAINT a_check":                                     "DROP CONSTRAINT a_check of a",
		"ALTER TABLE a ALTER b DROP DEFAULT":                                             "DROP DEFAULT of a.b",
		"ALTER TABLE a ALTER COLUMN b DROP NOT NULL":                                     "DROP NOT NULL of a.b",
		"ALTER TABLE a RENAME TO b":                                                      "RENAME TO b of a",
		"ALTER TABLE a RENAME COLUMN b TO c":                                             "RENAME COLUMN b TO c of a",
		"ALTER TABLE IF EXISTS a RENAME b TO c":                                          "RENAME b TO c of a",
		"ALTER TYPE mood RENAME VALUE 'a' TO 'b'":                                        "RENAME VALUE",
		"ALTER VIEW v RENAME TO w":                                                       "RENAME TO w of v",
		"ALTER TABLE a SET SCHEMA b":                                                     "SET SCHEMA",
		"ALTER TABLE a ALTER b TYPE bigint":                                              "the type of a.b changes",
		"ALTER TABLE a ALTER COLUMN b SET DATA TYPE text USING b":                        "the type of a.b changes",
		"ALTER TABLE a ALTER COLUMN type TYPE text":                                      "the type of a.type changes",
		"ALTER TABLE a ALTER b SET NOT NULL":                                             "SET NOT NULL of a.b",
		"ALTER TABLE a ADD CONSTRAINT x NOT NULL b":                                      "NOT NULL for a.b",
		"ALTER TABLE a ADD COLUMN b text NOT NULL":                                       "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD b text NOT NULL":                                              "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD COLUMN b text NOT NULL DEFAULT NULL":                          "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD COLUMN b uuid PRIMARY KEY":                                    "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD COLUMN IF NOT EXISTS b text NOT NULL":                         "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD b numeric(10, 2) CHECK (b > 0) NOT NULL":                      "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD b int, DROP c":                                                "DROP c of a",
		"SELECT 1; DROP TABLE a;":                                                        "DROP TABLE a",
		"CREATE TABLE b (x int); DROP TABLE a":                                           "DROP TABLE a",
		"CREATE TABLE b (x int); DROP TABLE b, a":                                        "DROP TABLE a",
		"CREATE TABLE IF NOT EXISTS a (x int); DROP TABLE a":                             "DROP TABLE a",
		"DROP TABLE a; CREATE TABLE a (x int)":                                           "DROP TABLE a",
		"CREATE TABLE a (x int); DROP TABLE a; DROP TABLE a":                             "DROP TABLE a",
		`CREATE TABLE "A" (x int); DROP TABLE a`:                                         "DROP TABLE a",
		"SELECT 'it''s'; DROP TABLE a":                                                   "DROP TABLE a",
		`SELECT E'it\'s'; DROP TABLE a`:                                                  "DROP TABLE a",
		`SELECT 'a\'; DROP TABLE a`:                                                      "DROP TABLE a",
		"/* a /* b */ c */ DROP TABLE a":                                                 "DROP TABLE a",
		"SELECT $a$ $$ ; $a$; DROP TABLE a":                                              "DROP TABLE a",
		"DO $$ BEGIN DROP TABLE a; END $$":                                               "DROP TABLE a",
		"DO $$ BEGIN IF true THEN ALTER TABLE a DROP b; END IF; END $$ LANGUAGE plpgsql": "DROP b of a",
		"DO $x$ BEGIN EXECUTE format('DROP TABLE %I', 'a'); END $x$":                     "EXECUTE",
		"DO 'BEGIN DROP TABLE a; END'":                                                   "single quotes",
		"ALTER TABLE a ADD b int NOT NULL DEFAULT 0; ALTER TABLE a ALTER b DROP DEFAULT": "DROP DEFAULT of a.b",
		"ALTER TABLE a ADD b int; ALTER TABLE a ALTER b SET NOT NULL":                    "SET NOT NULL of a.b",
	} {
		if lines, texts := unsafeLines(t, "-- +goose Up\n"+sql); len(lines) != 1 || lines[0] != 2 || !strings.Contains(texts, want) {
			t.Errorf("%s\n\tin lines %v: %q; want line 2 and %q", sql, lines, texts, want)
		}
	}
}

func TestSafeMigrations(t *testing.T) {
	for _, sql := range []string{
		"",
		"-- DROP TABLE a;\n/* DROP TABLE a; */",
		"SELECT 'DROP TABLE a;', \"DROP TABLE a;\" FROM b",
		"COMMENT ON TABLE a IS '; DROP TABLE a'",
		"CREATE TABLE a (b text NOT NULL, drop_at date NOT NULL); ALTER TABLE a DROP b; ALTER TABLE a ADD c int NOT NULL; ALTER TABLE a ALTER drop_at TYPE text; DROP TABLE a",
		"CREATE UNLOGGED TABLE public.a (b int); ALTER TABLE a RENAME b TO c; ALTER TABLE a RENAME TO d; DROP TABLE d",
		"CREATE INDEX a_new ON a (b); DROP INDEX a_new",
		"CREATE TABLE a (b int); CREATE TRIGGER t BEFORE INSERT ON a EXECUTE FUNCTION f(); DROP TRIGGER t ON a",
		// It only runs when somebody calls it.
		"CREATE FUNCTION f() RETURNS void LANGUAGE sql AS $$ DROP TABLE a; $$",
		"CREATE FUNCTION f() RETURNS void LANGUAGE plpgsql AS $f$ BEGIN DROP TABLE a; END $f$",
		"ALTER TABLE a ADD COLUMN b text",
		"ALTER TABLE a ADD COLUMN b text CHECK (b IS NOT NULL OR c)",
		"ALTER TABLE a ADD b text DEFAULT 'x' NOT NULL, ADD COLUMN c int NOT NULL DEFAULT (1 + 2)",
		"ALTER TABLE a ADD b bigserial PRIMARY KEY, ADD c int NOT NULL GENERATED ALWAYS AS IDENTITY",
		"ALTER TABLE a ADD CONSTRAINT x CHECK (b IS NOT NULL), ADD UNIQUE (b), ADD FOREIGN KEY (b) REFERENCES c",
		"ALTER TABLE a ALTER b SET DEFAULT 1; ALTER TYPE mood ADD VALUE 'new'; ALTER INDEX i SET (fillfactor = 70)",
		// The old version does not know the column.
		"ALTER TABLE a ADD b int; UPDATE a SET b = 1; ALTER TABLE a ALTER b SET DEFAULT 0, ALTER b SET NOT NULL",
		"DO LANGUAGE 'plpgsql' $$ BEGIN CREATE TABLE a (b int); DROP TABLE a; END $$",
		"-- +goose Down\nDROP TABLE a;",
		"-- safe: nobody has used it since May\nDROP TABLE a;",
		"  --SAFE: nobody uses it,\n  -- since May\n\n  ALTER TABLE a DROP b, DROP c;",
		"ALTER TABLE a\n  ADD c int,\n  -- safe: unused\n  DROP b;",
		"DO $$ BEGIN\n-- safe: unused\nDROP TABLE a;\nEND $$",
	} {
		if lines, texts := unsafeLines(t, "-- +goose Up\n"+sql); len(lines) > 0 {
			t.Errorf("%s\n\tis unsafe in lines %v: %s", sql, lines, texts)
		}
	}
}

func TestSafeCommentsCountOnlyForWhatIsBelow(t *testing.T) {
	for sql, want := range map[string][]int{
		"-- safe: x\nDROP TABLE a;\nDROP TABLE b;":                           {3},
		"DROP TABLE a; -- safe: x\nDROP TABLE b;":                            {1, 2},
		"DROP TABLE a -- safe: x\n;":                                         {1},
		"-- safe:\nDROP TABLE a;":                                            {2},
		"-- safe: <why>\nDROP TABLE a;":                                      {2},
		"-- unsafe: x\nDROP TABLE a;":                                        {2},
		"/* safe: x */\nDROP TABLE a;":                                       {2},
		"ALTER TABLE a\n  -- safe: x\n  DROP b,\n  DROP c;":                  {4},
		"SELECT '\n-- safe: x\n';\nDROP TABLE a;":                            {4},
		"SELECT '\n\n', $$\n$$,\n\"a\nb\"; /*\n*/ DROP TABLE a; DROP VIEW v": {7, 7},
		"DO $$\nBEGIN\n  DROP TABLE a;\n\n  DROP TABLE b;\nEND $$":           {3, 5},
	} {
		if lines, texts := unsafeLines(t, sql); !slices.Equal(lines, want) {
			t.Errorf("%s\n\tis unsafe in lines %v, want %v: %s", sql, lines, want, texts)
		}
	}
}

func TestSafeMigrationsStep(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write(t, root, "db/migrations/00001_a.sql", "-- +goose Up\nCREATE TABLE a (b int);\n")
	if err := safeMigrations(t.Context(), io.Discard); err != nil {
		t.Errorf("error = %v, want none", err)
	}
	// What the first file has made is an old table for the second.
	write(t, root, "db/migrations/00002_b.sql", "-- +goose Up\n\nALTER TABLE a DROP b;\n")
	var out strings.Builder
	only := slices.DeleteFunc(checkSteps(nil), func(s Step) bool { return s.Name != "migrations" })
	failed, _ := RunSteps(t.Context(), &out, only)
	for _, want := range []string{"db/migrations/00002_b.sql:3: DROP b of a", "two deploys", "-- safe: <why>"} {
		if failed != 1 || !strings.Contains(out.String(), want) {
			t.Errorf("failed = %d, %s; want %q", failed, out.String(), want)
		}
	}
}

// Whatever people write, the check itself never breaks down.
func FuzzReadSQL(f *testing.F) {
	for _, sql := range []string{"DROP TABLE a", "ALTER TABLE", "ALTER TABLE a ADD", "E'\\", "$a$ x", "/* /*", `"`, "DO $$ BEGIN", "DROP FUNCTION f(", "CREATE", "é 1.2 $1"} {
		f.Add(sql)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		found, err := unsafeMigrations(fstest.MapFS{"1.sql": {Data: []byte(sql)}})
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range found {
			if last := strings.Count(sql, "\n") + 1; u.line < 1 || u.line > last {
				t.Error(fmt.Sprintf("line %d of %d", u.line, last))
			}
		}
	})
}
