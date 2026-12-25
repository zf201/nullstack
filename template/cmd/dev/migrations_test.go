package main

import (
	"strings"
	"testing"
	"testing/fstest"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestOnlyWhatChangesTheDatabaseIsAnEdit(t *testing.T) {
	sum := func(sql string) string {
		found, err := readMigrations(fstest.MapFS{"00001_a.sql": {Data: []byte("-- +goose Up\n" + sql)}})
		if err != nil {
			t.Fatal(err)
		}
		return found.sums[0]
	}
	const first = "CREATE TABLE b (x text DEFAULT 'A -- b', \"Y\" int);\nSELECT $$ a  /* b */ $$;"
	if sum(`SELECT E'a\' -- b' , 1`) == sum(`SELECT E'a\' -- c', 1`) {
		t.Error("the text after an escaped quote does not count")
	}
	for sql, same := range map[string]bool{
		"-- The table.\n\ncreate table b(\n\tx TEXT default 'A -- b' , -- why\n\t\"Y\" int /* and\nmore */ ) ;\nSELECT $$ a  /* b */ $$;\n": true,
		strings.Replace(first, "x text", "x int", 1):   false,
		strings.Replace(first, "A -- b", "a -- b", 1):  false,
		strings.Replace(first, "A -- b", "A  -- b", 1): false,
		strings.Replace(first, `"Y"`, `"y"`, 1):        false,
		strings.Replace(first, "a  /*", "a /*", 1):     false,
		strings.Replace(first, "TABLE b", "TABLEb", 1): false,
	} {
		if got := sum(sql) == sum(first); got != same {
			t.Errorf("the same as the first = %t, want %t: %s", got, same, sql)
		}
	}
}

// noted makes a database that has migration 1, and says what a command then says
// about files.
func noted(t *testing.T, applied fstest.MapFS) (url string, say func(files fstest.MapFS) string) {
	t.Helper()
	url = testkit.EmptyDatabase(t)
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	testkit.Exec(t, pool, "CREATE TABLE goose_db_version (version_id bigint, is_applied boolean)")
	testkit.Exec(t, pool, "INSERT INTO goose_db_version VALUES (0, true), (1, true)")
	say = func(files fstest.MapFS) string {
		t.Helper()
		found, err := readMigrations(files)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := compareMigrations(t.Context(), url, found, true); err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		warnChanged(t.Context(), &out, url, found, true)
		return out.String()
	}
	if said := say(applied); said != "" {
		t.Errorf("says %q of what it sees first, want nothing", said)
	}
	return url, say
}

func file(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

func TestEditedMigrationIsNoticed(t *testing.T) {
	first := fstest.MapFS{"00001_a.sql": file("CREATE TABLE a ();"), "00002_b.sql": file("not applied")}
	_, say := noted(t, first)
	if said := say(fstest.MapFS{"00001_renamed.sql": first["00001_a.sql"], "00002_b.sql": file("still not applied")}); said != "" {
		t.Errorf("says %q, want nothing about what is the same or not applied", said)
	}
	for range 2 { // however often a command looks
		said := say(fstest.MapFS{"00001_a.sql": file("CREATE TABLE a (x int);")})
		undo, reset := strings.Index(said, "undo the edit and add another migration"), strings.Index(said, "null db reset")
		if !strings.Contains(said, "00001_a.sql changed after") || undo < 0 || reset < undo || strings.Contains(said, "--yes") {
			t.Errorf("says %q, want first how to keep the data, then the reset without --yes", said)
		}
	}
	said := say(fstest.MapFS{"00001_other.sql": file("CREATE TABLE other ();")})
	back, reset := strings.Index(said, "go back to the branch with 00001_a.sql"), strings.Index(said, "null db reset")
	if !strings.Contains(said, "the local database has 00001_a.sql as number 1, and this branch 00001_other.sql") || back < 0 || reset < back || strings.Contains(said, "--yes") {
		t.Errorf("says %q, want both files, and first how to keep the data", said)
	}

	// A merge gave it a new number: there is no branch to go back to.
	said = say(fstest.MapFS{"00001_other.sql": file("CREATE TABLE other ();"), "00002_a.sql": first["00001_a.sql"]})
	if !strings.Contains(said, "00001_a.sql is 00002_a.sql now") || strings.Contains(said, "go back") || !strings.Contains(said, "null db reset") {
		t.Errorf("says %q, want the new name and no branch", said)
	}
}

// After a change of the branch, the database keeps what the other one added.
func TestDatabaseAheadOfTheBranchIsNoticed(t *testing.T) {
	first := fstest.MapFS{"00001_a.sql": file("CREATE TABLE a ();")}
	url, say := noted(t, first)
	other := fstest.MapFS{"00002_b.sql": file("CREATE TABLE b ();")}
	said := say(other)
	back, reset := strings.Index(said, "go back to the branch that has 00001_a.sql"), strings.Index(said, "null db reset")
	if !strings.Contains(said, "the local database has 00001_a.sql, which this branch does not") || back < 0 || reset < back {
		t.Errorf("says %q, want the file, and first how to keep the data", said)
	}
	said = say(fstest.MapFS{"00002_a.sql": first["00001_a.sql"]})
	if !strings.Contains(said, "00001_a.sql is 00002_a.sql now") || strings.Contains(said, "go back") {
		t.Errorf("says %q, want the new number and no branch", said)
	}

	// Also if nobody noted what was applied, and without changing anything.
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	testkit.Exec(t, pool, "DROP TABLE null_dev_migrations")
	testkit.Exec(t, pool, "INSERT INTO goose_db_version VALUES (3, true)")
	files, err := readMigrations(other)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	warnChanged(t.Context(), &out, url, files, false)
	if said := out.String(); strings.Count(said, "which this branch does not") != 1 || !strings.Contains(said, "number 1, number 3") {
		t.Errorf("says %q, want both numbers in one warning", said)
	}
	if _, err := pool.Exec(t.Context(), "SELECT FROM null_dev_migrations"); err == nil {
		t.Error("looking made the table")
	}
}

func TestSameTitleIsNotTheSameMigration(t *testing.T) {
	_, say := noted(t, fstest.MapFS{"00001_a.sql": file("CREATE TABLE a ();")})
	said := say(fstest.MapFS{"00002_a.sql": file("CREATE TABLE other ();")})
	if strings.Contains(said, "now") || !strings.Contains(said, "go back to the branch that has 00001_a.sql") {
		t.Errorf("says %q, want that this branch does not have it", said)
	}
}

// goose refuses to apply it.
func TestMigrationBelowTheAppliedOnesIsNoticed(t *testing.T) {
	first := fstest.MapFS{"00001_a.sql": file("CREATE TABLE a ();"), "00005_mine.sql": file("CREATE TABLE mine ();")}
	url, say := noted(t, first)
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	testkit.Exec(t, pool, "INSERT INTO goose_db_version VALUES (5, true), (9, false)")
	first["00006_next.sql"] = file("CREATE TABLE next ();")
	if said := say(first); said != "" {
		t.Errorf("says %q, want nothing about the next one, or one that was taken back", said)
	}
	first["00003_b.sql"], first["00004_c.sql"] = file("CREATE TABLE b ();"), file("CREATE TABLE c ();")
	said := say(first)
	for _, want := range []string{
		"✗ migrations", "00003_b.sql, 00004_c.sql cannot be applied: the local database already has 00005_mine.sql",
		"rename 00003_b.sql to 00007_b.sql, 00004_c.sql to 00008_c.sql", "null db reset, which deletes all local data",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("says %q, want %q", said, want)
		}
	}
	found := lookAtMigrations(databaseFacts{pending: []string{"00003_b.sql"}, changed: []finding{{mark: problem, what: "migrations"}}})
	if len(found) != 1 {
		t.Errorf("doctor says %v, want no command that fails", found)
	}
}

func TestRepeatedNumberIsNamed(t *testing.T) {
	files, err := readMigrations(fstest.MapFS{"00001_a.sql": file("a"), "00002_b.sql": file("b"), "2_c.sql": file("c"), "00004_d.sql": file("d")})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing answers there: the files alone show it.
	_, found, err := askMigrations(t.Context(), "postgres://a:b@127.0.0.1:1/a", files)
	if err != nil || len(found) != 1 || found[0].mark != problem || found[0].what != "migrations" ||
		!strings.Contains(found[0].text, "00002_b.sql and 2_c.sql have the same number") || !strings.Contains(found[0].fix, "the next free number, 00005") {
		t.Errorf("found %v, %v; want the files and the next number", found, err)
	}
	if got := lookAtMigrations(databaseFacts{changed: found}); len(got) != 1 || got[0] != found[0] {
		t.Errorf("doctor says %v, want the same", got)
	}
	var out strings.Builder
	warnChanged(t.Context(), &out, "postgres://a:b@127.0.0.1:1/a", files, true)
	if !strings.Contains(out.String(), "have the same number") {
		t.Errorf("migrate says %q", out.String())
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
	if code, stdout, stderr := runIn(t, root, "db", "migrate"); code != 0 || !strings.Contains(stdout, "00001_base.sql changed after it was applied") {
		t.Errorf("migrate = %d, %q, %q; want 0 and the file", code, stdout, stderr)
	}

	testkit.Exec(t, pool, "DROP TABLE null_dev_migrations")
	t.Setenv("ENV", "production")
	t.Setenv("BASE_URL", "https://app.example.com")
	if code, _, stderr := runIn(t, root, "db", "migrate"); code != 0 {
		t.Fatalf("migrate = %d, %s", code, stderr)
	}
	if _, err := pool.Exec(t.Context(), "SELECT FROM null_dev_migrations"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("error = %v, want no table with ENV=production", err)
	}
}
