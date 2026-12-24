package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/testkit"
)

// What needs an operation and a job, here those of the example.

func TestHandlerServesCustomers(t *testing.T) {
	h := newTestApp(t, "development", testkit.Database(t))
	client := testkit.Client(t, h)
	client.Post("http://localhost/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)
	if got := client.Get("http://localhost/api/customers").Want(http.StatusOK).Body; !strings.Contains(string(got), "ana@example.com") {
		t.Errorf("list = %s, want the new customer", got)
	}
}

func TestRunServeWithoutJobs(t *testing.T) {
	url := migratedDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	t.Setenv("ENV", "development")
	const subject = "Subject: New customer: Ana\n"

	app := startServe(t, "--no-jobs")
	res, err := http.Post("http://"+app.addr+"/api/customers", "application/json", strings.NewReader(`{"name":"Ana","email":"ana@example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d, want 201", res.StatusCode)
	}
	app.stop()
	wantUntouchedJob(t, url)

	app = startServe(t)
	waitFor(t, "the mail", func() bool { return strings.Contains(app.stdout.String(), subject) })
	app.stop()
}

func TestRunJob(t *testing.T) {
	pool := testkit.Database(t)
	h := newTestApp(t, "development", pool)
	testkit.Client(t, h).Post("http://localhost/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)
	setEnv(t, "DATABASE_URL", pool.Config().ConnString())
	const kind = "customers.created"

	var stdout, stderr testkit.Buffer
	if code := run(t.Context(), []string{"job", "run", kind}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "ENV=development") {
		t.Errorf("outside development: run = %d, %q; want 1 and the reason", code, stderr.String())
	}
	t.Setenv("ENV", "development")
	if code := run(t.Context(), []string{"job", "run", "nope"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), kind) {
		t.Errorf("unknown job: run = %d, %q; want 1 and the jobs there are", code, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("output = %q, want none yet", stdout.String())
	}
	if code := run(t.Context(), []string{"job", "run"}, &stdout, &stderr); code != 0 || !strings.HasSuffix(stdout.String(), "\n"+kind+"\n") {
		t.Errorf("no job: run = %d, %q, %q; want a list", code, stdout.String(), stderr.String())
	}
	if code := run(t.Context(), []string{"job", "run", kind}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Subject: New customer: Ana\n") {
		t.Errorf("run = %d, %q, %q; want 0 and the mail", code, stdout.String(), stderr.String())
	}
	wantUntouchedJob(t, pool.Config().ConnString())

	t.Setenv("DATABASE_URL", "postgres://app:app@db.example.com:5432/app")
	if code := run(t.Context(), []string{"job", "run", kind}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "db.example.com") {
		t.Errorf("another computer's database: run = %d, %q; want 1 and the reason", code, stderr.String())
	}
}

func TestRunServeLogsToTheFile(t *testing.T) {
	setEnv(t, "DATABASE_URL", migratedDatabase(t))
	t.Setenv("ENV", "development")
	path := filepath.Join(t.TempDir(), "app.log")
	t.Setenv("LOG_FILE", path)

	app := startServe(t)
	res, err := http.Post("http://"+app.addr+"/api/customers", "application/json", strings.NewReader(`{"name":"Ana","email":"ana@example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	// Mail is not the log: it stays on the console.
	waitFor(t, "the mail", func() bool { return strings.Contains(app.stdout.String(), "Subject: New customer: Ana\n") })
	app.stop()

	logged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{`"msg":"listening"`, `"msg":"stopping"`} {
		if !strings.Contains(string(logged), message) {
			t.Errorf("log file = %s, want %s", logged, message)
		}
	}
	if strings.Contains(app.stdout.String(), `"level"`) {
		t.Errorf("standard output = %s, want no log there", app.stdout)
	}
}

func TestRunServeOnABusyPortRunsNoJobs(t *testing.T) {
	pool := testkit.Database(t)
	h := newTestApp(t, "development", pool)
	testkit.Client(t, h).Post("http://localhost/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)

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

func TestRunRoutes(t *testing.T) {
	t.Chdir(t.TempDir()) // without a .env
	for _, name := range []string{"ENV", "DATABASE_URL", "BASE_URL", "MAIL_FROM"} {
		t.Setenv(name, "")
	}
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), []string{"routes"}, &stdout, &stderr); code != 0 || stderr.Len() > 0 {
		t.Fatalf("run = %d, %q; want 0", code, stderr.String())
	}
	var got [][]string
	for line := range strings.Lines(stdout.String()) {
		got = append(got, strings.Fields(line))
	}
	want := []string{"POST", "/api/customers", "create-customer", "signed", "in"}
	if !slices.ContainsFunc(got, func(row []string) bool { return slices.Equal(row, want) }) {
		t.Errorf("routes = %s, want a line with %q", stdout.String(), want)
	}
	if !slices.IsSortedFunc(got, func(a, b []string) int { return strings.Compare(a[1], b[1]) }) {
		t.Errorf("routes = %s, want them sorted by path", stdout.String())
	}
}

// Two instances overlap when one fails to stop. The second must not work jobs.
// wantUntouchedJob checks that the only job waits for its first attempt, and that
// no instance has started its jobs, which registers the queue right away.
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
