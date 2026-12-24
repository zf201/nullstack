package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/testkit"
)

func number(t *testing.T, pool *pgxpool.Pool, sql string) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A later migration must not break the sample data unnoticed.
func TestSampleDataFitsTheTables(t *testing.T) {
	pool := testkit.Database(t)
	for range 2 {
		if err := runSeed(t.Context(), pool, read(t, "../..", seedFile)); err != nil {
			t.Fatalf("%v; correct the file as the tables are now", err)
		}
	}
	if n := number(t, pool, "SELECT count(*) FROM customers"); n == 0 {
		t.Error("there are no samples")
	}
	if n := number(t, pool, "SELECT count(*) FROM river_job"); n != 0 {
		t.Errorf("the samples save %d jobs, which would send mail", n)
	}
	err := runSeed(t.Context(), pool, "SELECT 1;\n\nSELECT nothing;\n")
	if err == nil || !strings.Contains(err.Error(), "db/seed.sql:3: ") {
		t.Errorf("error = %v, want the line of the file", err)
	}
}

func TestSamplesComeOnlyOnce(t *testing.T) {
	root := t.TempDir()
	write(t, root, seedFile, "INSERT INTO customers (name, email) VALUES ('Ana', 'ana@example.com') ON CONFLICT DO NOTHING;")
	t.Chdir(root)
	const count = "SELECT count(*) FROM customers"

	pool := testkit.Database(t)
	url := pool.Config().ConnString()
	addSamplesOnce(t.Context(), io.Discard, url)
	if n := number(t, pool, count); n != 1 {
		t.Errorf("a new database has %d customers, want the sample", n)
	}
	testkit.Exec(t, pool, "DELETE FROM customers")
	addSamplesOnce(t.Context(), io.Discard, url)
	if n := number(t, pool, count); n != 0 {
		t.Error("deleted samples come back")
	}

	pool = testkit.Database(t)
	url = pool.Config().ConnString()
	testkit.Exec(t, pool, "INSERT INTO customers (name, email) VALUES ('Real', 'real@example.com')")
	addSamplesOnce(t.Context(), io.Discard, url)
	if n := number(t, pool, count); n != 1 {
		t.Errorf("a database in use has %d customers, want only its own", n)
	}
	testkit.Exec(t, pool, "DELETE FROM customers")
	addSamplesOnce(t.Context(), io.Discard, url)
	if n := number(t, pool, count); n != 0 {
		t.Error("a database that was in use gets samples")
	}

	var out strings.Builder
	write(t, root, seedFile, "SELECT nothing;")
	addSamplesOnce(context.Background(), &out, testkit.Database(t).Config().ConnString())
	if !strings.Contains(out.String(), "! Sample data") || !strings.Contains(out.String(), "null db seed") {
		t.Errorf("broken samples = %q, want a warning", out.String())
	}
}

func TestSeedAndReset(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	root := t.TempDir()
	write(t, root, seedFile, read(t, "../..", seedFile))
	customers := func() string {
		_, stdout, stderr := runIn(t, root, "db", "reset", "--yes")
		return stdout + stderr
	}
	if said := customers(); strings.Contains(said, "Sample data") {
		t.Errorf("reset outside development says %q, want no samples", said)
	}
	if code, _, stderr := runIn(t, root, "db", "seed"); code != 1 || !strings.Contains(stderr, "ENV=development") {
		t.Errorf("seed outside development = %d, %q; want a refusal", code, stderr)
	}
	t.Setenv("ENV", "development")
	if said := customers(); !strings.Contains(said, "added from db/seed.sql") {
		t.Errorf("reset says %q, want the samples", said)
	}
	code, stdout, stderr := runIn(t, root, "db", "reset", "--yes", "--empty")
	if code != 0 || strings.Contains(stdout, "Sample data") {
		t.Errorf("reset --empty = %d, %q, %q; want no samples", code, stdout, stderr)
	}
	if fresh, err := isFresh(t.Context(), url); err != nil || fresh {
		t.Errorf("after reset --empty fresh = %t, %v; want null dev to add no samples", fresh, err)
	}
	if code, stdout, stderr := runIn(t, root, "db", "seed"); code != 0 || !strings.Contains(stdout, "added") {
		t.Errorf("seed = %d, %q, %q; want 0", code, stdout, stderr)
	}
}
