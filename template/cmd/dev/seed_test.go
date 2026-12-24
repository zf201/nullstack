package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/db"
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
	content, err := os.ReadFile("../../" + seedFile)
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("this project has no samples")
	} else if err != nil {
		t.Fatal(err)
	}
	pool := testkit.Database(t)
	if _, err := runSeed(t.Context(), pool, string(content)); err != nil {
		t.Fatalf("%v; correct the file as the tables are now", err)
	}
	if n := number(t, pool, "SELECT count(*) FROM river_job"); n != 0 {
		t.Errorf("the samples save %d jobs, which would send mail", n)
	}
}

func TestSeedCountsAndNamesTheLine(t *testing.T) {
	pool := testkit.Database(t)
	rows, err := runSeed(t.Context(), pool, "CREATE TABLE a (n int PRIMARY KEY);\nINSERT INTO a VALUES (1), (2);\nINSERT INTO a VALUES (2), (3) ON CONFLICT DO NOTHING;\nUPDATE a SET n = n + 10;")
	if err != nil || rows != 3 {
		t.Errorf("rows = %d, %v; want the 3 that were added", rows, err)
	}
	_, err = runSeed(t.Context(), pool, "INSERT INTO a VALUES (9);\n\nSELECT nothing;\n")
	if err == nil || !strings.Contains(err.Error(), "db/seed.sql:3: ") {
		t.Errorf("error = %v, want the line of the file", err)
	}
	if n := number(t, pool, "SELECT count(*) FROM a"); n != 3 {
		t.Errorf("%d rows, want nothing of a file that fails", n)
	}
}

// Migrations may insert rows, so rows say nothing about whether a database is new.
func TestNewDatabaseGetsSamplesOnce(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	if fresh, err := isNew(t.Context(), url); err != nil || !fresh {
		t.Errorf("an empty database is new = %t, %v; want true", fresh, err)
	}
	pool := testkit.Database(t)
	if fresh, err := isNew(t.Context(), pool.Config().ConnString()); err != nil || fresh {
		t.Errorf("a migrated database without rows is new = %t, %v; want false", fresh, err)
	}

	root := t.TempDir()
	write(t, root, "go.mod", "module x\n\ngo 1.27\n")
	broken := strings.Replace(fakeApp, `fmt.Println("nothing to apply")`, "os.Exit(1)", 1)
	write(t, root, "cmd/app/main.go", broken)
	write(t, root, seedFile, "INSERT INTO customers (name, email) VALUES ('Ana', 'ana@example.com');")
	t.Chdir(root)
	testkit.Exec(t, pool, "INSERT INTO customers (name, email) VALUES ('From a migration', 'first@example.com')")
	var out testkit.Buffer
	api := &apiServer{out: &out, bin: t.TempDir(), grace: time.Second, database: pool.Config().ConnString(), samples: true}
	defer api.stop(nil)
	const count = "SELECT count(*) FROM customers"
	api.rebuild(t.Context(), nil)
	if n := number(t, pool, count); n != 1 || !api.samples {
		t.Errorf("%d customers after a failed migration, want the samples to wait", n)
	}
	write(t, root, "cmd/app/main.go", fakeApp)
	api.rebuild(t.Context(), nil)
	testkit.Exec(t, pool, "DELETE FROM customers WHERE name = 'Ana'")
	write(t, root, "cmd/app/main.go", strings.Replace(fakeApp, "VERSION", "two", 1))
	api.rebuild(t.Context(), nil)
	if n := number(t, pool, count); n != 1 || strings.Count(out.String(), "1 row added to ") != 1 {
		t.Errorf("%d customers, want the sample once, and not again after it was deleted: %s", n, out.String())
	}

	write(t, root, seedFile, "SELECT nothing;")
	api.samples = true
	write(t, root, "cmd/app/main.go", fakeApp)
	api.rebuild(t.Context(), nil)
	if !strings.Contains(out.String(), "! Sample data") || !strings.Contains(out.String(), "null db seed") || api.process == nil {
		t.Errorf("broken samples = %q, want a warning, and the app", out.String())
	}
}

func TestOnlyDevelopmentAddsSamples(t *testing.T) {
	setEnv(t, "DATABASE_URL", "")
	for name, c := range map[string]struct {
		env, before string
		want        int
	}{
		"development":         {"development", "", 1},
		"not a new database":  {"development", "; CREATE TABLE goose_db_version ()", 0},
		"another environment": {"test", "", 0},
	} {
		url := testkit.EmptyDatabase(t)
		pool, err := db.Open(t.Context(), url)
		if err != nil {
			t.Fatal(err)
		}
		testkit.Exec(t, pool, "CREATE TABLE a (n int)"+c.before)
		t.Setenv("ENV", c.env)
		t.Setenv("DATABASE_URL", url)
		t.Setenv("PORT", freePort(t))
		t.Setenv("WEB_PORT", freePort(t))
		root := t.TempDir()
		write(t, root, "go.mod", "module x\n\ngo 1.27\n")
		write(t, root, "cmd/app/main.go", fakeApp)
		write(t, root, seedFile, "INSERT INTO a VALUES (1);")
		program(t, filepath.Join(root, "web/node_modules/.bin"), "vite", "sleep 60")
		t.Chdir(root)
		ctx, stop := context.WithCancel(t.Context())
		var out testkit.Buffer
		ended := make(chan int)
		go func() { ended <- run(ctx, []string{"dev"}, nil, &out, &out) }()
		eventually(t, "the app", func() bool { return strings.Contains(out.String(), "serving") })
		stop()
		<-ended
		if n := number(t, pool, "SELECT count(*) FROM a"); n != c.want {
			t.Errorf("%s: %d samples, want %d: %s", name, n, c.want, out.String())
		}
		pool.Close()
	}
}

func TestSeedAndReset(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	root := t.TempDir()
	write(t, root, seedFile, "INSERT INTO customers (name, email) SELECT n, n || '@example.com' FROM generate_series(1, 12) AS n;")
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
	if said := customers(); !strings.Contains(said, "12 rows added to ") {
		t.Errorf("reset says %q, want the samples", said)
	}
	code, stdout, stderr := runIn(t, root, "db", "reset", "--yes", "--empty")
	if code != 0 || strings.Contains(stdout, "Sample data") {
		t.Errorf("reset --empty = %d, %q, %q; want no samples", code, stdout, stderr)
	}
	if fresh, err := isNew(t.Context(), url); err != nil || fresh {
		t.Errorf("after reset --empty new = %t, %v; want null dev to add no samples", fresh, err)
	}
	if code, stdout, stderr := runIn(t, root, "db", "seed"); code != 0 || !strings.Contains(stdout, "added") {
		t.Errorf("seed = %d, %q, %q; want 0", code, stdout, stderr)
	}
	if err := os.Remove(filepath.Join(root, seedFile)); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"db", "seed"}, {"db", "reset", "--yes"}} {
		if code, stdout, stderr := runIn(t, root, args...); code != 0 || strings.Contains(stdout, "Sample data") || stderr != "" {
			t.Errorf("%q without samples = %d, %q, %q; want 0 and none", args, code, stdout, stderr)
		}
	}
}
