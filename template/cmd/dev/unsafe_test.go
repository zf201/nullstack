package main

import (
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
		"DROP TABLE a":                                                                       "DROP TABLE a",
		"drop table if exists public.a cascade":                                              "DROP TABLE a",
		`DROP TABLE "Old Things"`:                                                            "Old Things",
		"DROP INDEX CONCURRENTLY a_key":                                                      "DROP INDEX a_key",
		"DROP MATERIALIZED VIEW a":                                                           "DROP MATERIALIZED VIEW a",
		"DROP FUNCTION f(int, text)":                                                         "DROP FUNCTION f",
		"DROP TRIGGER t ON a":                                                                "DROP TRIGGER t",
		"DROP OWNED BY app":                                                                  "DROP OWNED",
		"DROP/* now */TABLE/**/a":                                                            "DROP TABLE a",
		"ALTER TABLE a DROP COLUMN b":                                                        "DROP COLUMN b of a",
		"ALTER TABLE a DROP b":                                                               "DROP b of a",
		"ALTER TABLE a ALTER b DROP DEFAULT":                                                 "DROP DEFAULT of a.b",
		"ALTER TABLE a ALTER COLUMN b DROP NOT NULL":                                         "DROP NOT NULL of a.b",
		"ALTER TABLE a RENAME TO b":                                                          "RENAME TO b of a",
		"ALTER TABLE a RENAME COLUMN b TO c":                                                 "RENAME COLUMN b TO c of a",
		"ALTER TABLE IF EXISTS a RENAME b TO c":                                              "RENAME b TO c of a",
		"ALTER TYPE mood RENAME VALUE 'a' TO 'b'":                                            "RENAME VALUE",
		"ALTER VIEW v RENAME TO w":                                                           "RENAME TO w of v",
		"ALTER TABLE a SET SCHEMA b":                                                         "SET SCHEMA",
		"ALTER TABLE a ALTER b TYPE bigint":                                                  "the type of a.b changes",
		"ALTER TABLE a ALTER COLUMN b SET DATA TYPE text USING b":                            "the type of a.b changes",
		"ALTER TABLE a ALTER COLUMN type TYPE text":                                          "the type of a.type changes",
		"ALTER TABLE a ALTER b SET NOT NULL":                                                 "SET NOT NULL of a.b",
		"ALTER TABLE a ADD CONSTRAINT x NOT NULL b":                                          "NOT NULL for a.b",
		"ALTER TABLE a ADD COLUMN b text NOT NULL":                                           "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD b text NOT NULL":                                                  "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD COLUMN b text NOT NULL DEFAULT NULL":                              "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD COLUMN b uuid PRIMARY KEY":                                        "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD COLUMN IF NOT EXISTS b text NOT NULL":                             "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD b numeric(10, 2) CHECK (b > 0) NOT NULL":                          "a.b is NOT NULL and has no DEFAULT",
		"ALTER TABLE a ADD b int, DROP c":                                                    "DROP c of a",
		"SELECT 1; DROP TABLE a;":                                                            "DROP TABLE a",
		"CREATE TABLE b (x int); DROP TABLE a":                                               "DROP TABLE a",
		"CREATE TABLE b (x int); DROP TABLE b, a":                                            "DROP TABLE a",
		"CREATE TABLE IF NOT EXISTS a (x int); DROP TABLE a":                                 "DROP TABLE a",
		"DROP TABLE a; CREATE TABLE a (x int)":                                               "DROP TABLE a",
		"CREATE TABLE a (x int); DROP TABLE a; DROP TABLE a":                                 "DROP TABLE a",
		`CREATE TABLE "A" (x int); DROP TABLE a`:                                             "DROP TABLE a",
		"SELECT 'it''s'; DROP TABLE a":                                                       "DROP TABLE a",
		`SELECT E'it\'s'; DROP TABLE a`:                                                      "DROP TABLE a",
		`SELECT 'a\'; DROP TABLE a`:                                                          "DROP TABLE a",
		"/* a /* b */ c */ DROP TABLE a":                                                     "DROP TABLE a",
		"SELECT $a$ $$ ; $a$; DROP TABLE a":                                                  "DROP TABLE a",
		"DO $$ BEGIN DROP TABLE a; END $$":                                                   "DROP TABLE a",
		"DO $$ BEGIN IF true THEN ALTER TABLE a DROP b; END IF; END $$ LANGUAGE plpgsql":     "DROP b of a",
		"DO $x$ BEGIN EXECUTE format('DROP TABLE %I', 'a'); END $x$":                         "EXECUTE",
		"DO 'BEGIN DROP TABLE a; END'":                                                       "single quotes",
		"ALTER TABLE a ADD b int NOT NULL DEFAULT 0; ALTER TABLE a ALTER b DROP DEFAULT":     "DROP DEFAULT of a.b",
		"ALTER TABLE a ADD b int; ALTER TABLE a ALTER b SET NOT NULL":                        "SET NOT NULL of a.b",
		"ALTER TABLE a ADD value text NOT NULL":                                              "a.value is NOT NULL",
		"ALTER TABLE a ADD exclude text NOT NULL":                                            "a.exclude is NOT NULL",
		"ALTER TABLE a ADD generated text NOT NULL":                                          "a.generated is NOT NULL",
		"ALTER TABLE a ADD b text NOT NULL DEFAULT (NULL)":                                   "a.b is NOT NULL",
		"ALTER TABLE a ALTER b SET DEFAULT NULL":                                             "SET DEFAULT NULL of a.b",
		"ALTER TABLE a ADD PRIMARY KEY (b)":                                                  "PRIMARY KEY on a",
		"ALTER TABLE a ADD b int; ALTER TABLE a ADD PRIMARY KEY (b)":                         "PRIMARY KEY on a",
		"CREATE INDEX a ON b (c); DROP TABLE a":                                              "DROP TABLE a",
		"CREATE TEMP TABLE a (x int); DROP TABLE public.a":                                   "DROP TABLE a",
		"CREATE TEMP TABLE a (x int); DROP TABLE a; DROP TABLE a":                            "DROP TABLE a",
		"CREATE OR REPLACE VIEW v AS SELECT 1; DROP VIEW v":                                  "DROP VIEW v",
		"CREATE TRIGGER t BEFORE UPDATE OF x ON b EXECUTE FUNCTION f(); DROP TRIGGER t ON a": "DROP TRIGGER t",
		"ALTER TABLE a ADD COLUMN IF NOT EXISTS b int; ALTER TABLE a ALTER b TYPE text":      "the type of a.b changes",
		"ALTER TABLE a ADD COLUMN IF NOT EXISTS b int; ALTER TABLE a ADD UNIQUE (b)":         "UNIQUE on a",
		"ALTER TABLE a ADD UNIQUE (b)":                                                       "UNIQUE on a",
		"ALTER TABLE a ADD CONSTRAINT x UNIQUE USING INDEX i":                                "UNIQUE on a",
		"CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS i ON ONLY public.a (lower(b))":       "UNIQUE INDEX on a",
		"CREATE UNIQUE INDEX ON a (b)":                                                       "UNIQUE INDEX on a",
		"ALTER TABLE a ADD CONSTRAINT x CHECK (b > 0) NOT VALID":                             "CHECK on a",
		"ALTER TABLE a ADD b int; ALTER TABLE a ADD CHECK (b IS NOT NULL OR c)":              "CHECK on a",
		"ALTER TABLE a DROP CONSTRAINT x; ALTER TABLE a ADD CONSTRAINT y CHECK (b > 0)":      "CHECK on a",
		"ALTER TABLE b DROP CONSTRAINT x; ALTER TABLE a ADD CONSTRAINT x CHECK (b > 0)":      "CHECK on a",
		"ALTER TABLE a DROP CONSTRAINT x, ADD CONSTRAINT x UNIQUE (b)":                       "UNIQUE on a",
		"ALTER DOMAIN d ADD CHECK (VALUE > 0)":                                               "CHECK on d",
		"ALTER TABLE a ADD FOREIGN KEY (b) REFERENCES c":                                     "FOREIGN KEY on a",
		"ALTER TABLE a ADD EXCLUDE USING gist (b WITH &&)":                                   "EXCLUDE on a",
		"TRUNCATE a": "TRUNCATE a",
		"CREATE TABLE b (x int); TRUNCATE TABLE ONLY b, public.a CASCADE": "TRUNCATE a",
		"DELETE FROM a": "DELETE of a without WHERE",
		"DELETE FROM a USING (SELECT 1 WHERE true) x":                                    "DELETE of a without WHERE",
		"UPDATE ONLY a AS x SET b = (SELECT 1 WHERE true)":                               "UPDATE of a without WHERE",
		"WITH x AS (DELETE FROM a RETURNING *) INSERT INTO c SELECT * FROM x WHERE true": "DELETE of a without WHERE",
		"DO $$ BEGIN DELETE FROM a; END $$":                                              "DELETE of a without WHERE",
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
		// What the old version writes still fits.
		"ALTER TABLE ONLY a DROP CONSTRAINT a_check; ALTER TABLE a DROP CONSTRAINT IF EXISTS a_key CASCADE",
		"ALTER TABLE a DROP CONSTRAINT a_b_check, ADD CONSTRAINT a_b_check CHECK (b IN ('x', 'y'))",
		"-- safe: replaced below\nALTER TABLE a DROP CONSTRAINT c;\nALTER TABLE a ADD CONSTRAINT c CHECK (b > 0)",
		// It leaves the new column empty.
		"ALTER TABLE a ADD b int UNIQUE, ADD c int CHECK (c > 0) REFERENCES d",
		"ALTER TABLE a ADD b int, ADD c text; ALTER TABLE a ADD CONSTRAINT x CHECK (b IS NOT NULL OR length(c::text) IN (1, 2)), ADD UNIQUE (b), ADD FOREIGN KEY (d, b) REFERENCES e",
		"ALTER TABLE public.a ADD b text; CREATE UNIQUE INDEX a_b ON a USING btree (lower(b))",
		"ALTER TABLE a ADD b int DEFAULT 0; ALTER TABLE a ADD PRIMARY KEY (b)",
		"CREATE TABLE a (b int); CREATE UNIQUE INDEX ON a (b); ALTER TABLE a ADD CHECK (b > 0), ADD PRIMARY KEY (b); TRUNCATE a; DELETE FROM a; UPDATE a SET b = 1",
		"CREATE INDEX IF NOT EXISTS i ON a (b); ALTER TABLE a VALIDATE CONSTRAINT x",
		"DELETE FROM a WHERE b; DELETE FROM ONLY a AS x USING c WHERE x.b = c.b; UPDATE a x SET b = (SELECT 1) WHERE x.c; UPDATE a SET b = 1 WHERE b IS NULL",
		"WITH x AS (DELETE FROM a WHERE b RETURNING *) INSERT INTO c SELECT * FROM x",
		"WITH x AS (SELECT 1) INSERT INTO a SELECT * FROM x ON CONFLICT (b) DO UPDATE SET b = 1",
		"SELECT * FROM a FOR UPDATE; INSERT INTO a VALUES (1) ON CONFLICT (b) DO UPDATE SET b = 1",
		"CREATE TEMP TABLE x (b int); DROP TABLE x",
		"CREATE POLICY p ON a; DROP POLICY p ON a",
		"ALTER TABLE a ALTER b SET DEFAULT 1; ALTER TYPE mood ADD VALUE 'new'; ALTER INDEX i SET (fillfactor = 70)",
		// The old version does not know the column.
		"ALTER TABLE a ADD b int; UPDATE a SET b = 1 WHERE b IS NULL; ALTER TABLE a ALTER b SET DEFAULT 0, ALTER b SET NOT NULL",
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
		"-- safe: x\nDROP TABLE a;\nDROP TABLE b;":          {3},
		"DROP TABLE a; -- safe: x\nDROP TABLE b;":           {1, 2},
		"DROP TABLE a -- safe: x\n;":                        {1},
		"-- safe:\nDROP TABLE a;":                           {2},
		"-- safe: <why>\nDROP TABLE a;":                     {2},
		"-- unsafe: x\nDROP TABLE a;":                       {2},
		"/* safe: x */\nDROP TABLE a;":                      {2},
		"ALTER TABLE a\n  -- safe: x\n  DROP b,\n  DROP c;": {4},
		// goose goes on, too.
		"SELECT 1; -- +goose Down\nDROP TABLE a;":                            {2},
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
	for _, sql := range []string{"DROP TABLE a", "ALTER TABLE", "ALTER TABLE a ADD", "E'\\", "$a$ x", "/* /*", `"`, "DO $$ BEGIN", "DROP FUNCTION f(", "CREATE", "CREATE UNIQUE INDEX", "ALTER TABLE a ADD CHECK (", "ALTER TABLE a ADD UNIQUE", "UPDATE", "WITH x AS (DELETE FROM", "TRUNCATE a,", "é 1.2 $1"} {
		f.Add(sql)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		found, err := unsafeMigrations(fstest.MapFS{"1.sql": {Data: []byte(sql)}})
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range found {
			if last := strings.Count(sql, "\n") + 1; u.line < 1 || u.line > last {
				t.Errorf("line %d of %d", u.line, last)
			}
		}
	})
}
