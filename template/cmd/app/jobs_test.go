package main

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/testkit"
)

// platformJob is one that every app has, whatever its modules are.
const platformJob = "cache.remove_expired"

// saveJob saves a job as a request would, and returns its ID.
func saveJob(t *testing.T, pool *pgxpool.Pool) (id int64) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "INSERT INTO river_job (kind, args, max_attempts) VALUES ($1, '{}', 3) RETURNING id", platformJob).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRunServeWithoutJobs(t *testing.T) {
	pool := testkit.Database(t)
	id := saveJob(t, pool)
	setEnv(t, "DATABASE_URL", pool.Config().ConnString())
	useCache(t, "postgres", "") // platformJob is of this one

	startServe(t, "--no-jobs").stop()
	wantUntouchedJob(t, pool.Config().ConnString())

	app := startServe(t)
	testkit.WaitForJob(t, pool, id, "completed")
	app.stop()
}

func TestRunJob(t *testing.T) {
	pool := testkit.Database(t)
	saveJob(t, pool)
	testkit.Exec(t, pool, "INSERT INTO cache_entries (key, value, expires_at) VALUES ('old', '', now() - interval '1 day')")
	setEnv(t, "DATABASE_URL", pool.Config().ConnString())
	useCache(t, "postgres", "") // platformJob is of this one

	var stdout, stderr testkit.Buffer
	if code := run(t.Context(), []string{"job", "run", platformJob}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "ENV=development") {
		t.Errorf("outside development: run = %d, %q; want 1 and the reason", code, stderr.String())
	}
	t.Setenv("ENV", "development")
	if code := run(t.Context(), []string{"job", "run", "nope"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), platformJob) {
		t.Errorf("unknown job: run = %d, %q; want 1 and the jobs there are", code, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("output = %q, want none yet", stdout.String())
	}
	if code := run(t.Context(), []string{"job", "run"}, &stdout, &stderr); code != 0 || !strings.Contains("\n"+stdout.String(), "\n"+platformJob+"\n") {
		t.Errorf("no job: run = %d, %q, %q; want a list", code, stdout.String(), stderr.String())
	}
	if code := run(t.Context(), []string{"job", "run", platformJob}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "done: "+platformJob+"\n") {
		t.Errorf("run = %d, %q, %q; want that it is done", code, stdout.String(), stderr.String())
	}
	var left int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM cache_entries").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d entries are left, %v; want that the job removed the old one", left, err)
	}
	wantUntouchedJob(t, pool.Config().ConnString())

	t.Setenv("DATABASE_URL", "postgres://app:app@db.example.com:5432/app")
	if code := run(t.Context(), []string{"job", "run", platformJob}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "db.example.com") {
		t.Errorf("another computer's database: run = %d, %q; want 1 and the reason", code, stderr.String())
	}
}

// Two instances overlap when one fails to stop. The second must not work jobs.
func TestRunServeOnABusyPortRunsNoJobs(t *testing.T) {
	pool := testkit.Database(t)
	saveJob(t, pool)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	setEnv(t, "PORT", port)
	t.Setenv("DATABASE_URL", pool.Config().ConnString())
	var stdout, stderr testkit.Buffer
	if code := run(t.Context(), []string{"serve"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "address already in use") {
		t.Errorf("run = %d, %q; want 1 and the reason", code, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("output = %q, want none", stdout.String())
	}
	wantUntouchedJob(t, pool.Config().ConnString())
}

func wantUntouchedJob(t *testing.T, url string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var state string
	var attempt, queues int
	err = conn.QueryRow(t.Context(), "SELECT state, attempt, (SELECT count(*) FROM river_queue) FROM river_job").Scan(&state, &attempt, &queues)
	if err != nil || state != "available" || attempt != 0 || queues != 0 {
		t.Errorf("job is %s after %d attempts with %d queues, %v; want it untouched", state, attempt, queues, err)
	}
}
