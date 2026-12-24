package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/platform/testkit"
)

func newTestApp(t *testing.T, env string, pool *pgxpool.Pool) (http.Handler, *jobs.Client) {
	t.Helper()
	cfg := config.Config{Env: env, MailFrom: "app@example.com"}
	h, jobClient, err := newApp(cfg, pool, mail.NewConsole(io.Discard), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return h, jobClient
}

func TestHandlerAnswersHealth(t *testing.T) {
	h, _ := newTestApp(t, "test", nil)
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/health", http.StatusOK},
		{"POST", "/health", http.StatusMethodNotAllowed},
		{"GET", "/nope", http.StatusNotFound},
		{"GET", "/api/nope", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.status)
		}
		if strings.HasPrefix(c.path, "/api/") && !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Errorf("%s %s body = %s, want a problem", c.method, c.path, rec.Body)
		}
	}
}

func TestHandlerServesCustomers(t *testing.T) {
	h, _ := newTestApp(t, "development", testkit.Database(t))
	client := testkit.Client(t, h)
	client.Post("/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)
	if got := client.Get("/api/customers").Want(http.StatusOK).Body; !strings.Contains(string(got), "ana@example.com") {
		t.Errorf("list = %s, want the new customer", got)
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"serve", "extra"}, {"serve", "--no-jobs", "extra"}, {"migrate", "--nope"}} {
		var stderr bytes.Buffer
		code := run(context.Background(), args, &bytes.Buffer{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "serve") {
			t.Errorf("run(%q) = %d, %q; want 2 and the valid commands", args, code, stderr.String())
		}
	}
}

// buffer is an output that the app writes while the test reads.
type buffer struct {
	mu      sync.Mutex
	content bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.String()
}

// serving is a running "app serve".
type serving struct {
	addr   string
	stdout *buffer
	stop   func() // as SIGTERM does; checks that the app exits with 0
}

func startServe(t *testing.T, args ...string) serving {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	l.Close()
	t.Setenv("PORT", port)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var stdout, stderr buffer
	exited := make(chan int, 1)
	go func() { exited <- run(ctx, append([]string{"serve"}, args...), &stdout, &stderr) }()
	waitFor(t, "serve to listen on "+addr, func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	return serving{addr, &stdout, func() {
		t.Helper()
		cancel()
		select {
		case code := <-exited:
			if code != 0 || stderr.String() != "" {
				t.Errorf("run = %d, %q; want 0", code, stderr.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("serve did not stop")
		}
	}}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("gave up waiting for " + what)
		}
	}
}

// migratedDatabase returns the address of a new database with all tables.
func migratedDatabase(t *testing.T) string {
	t.Helper()
	pool := testkit.Database(t)
	defer pool.Close()
	return pool.Config().ConnString()
}

func TestRunServeStopsCleanly(t *testing.T) {
	url := migratedDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	app := startServe(t)
	if n := connections(t, url); n == 0 {
		t.Error("serve did not open the database")
	}
	app.stop()
	for _, problem := range []string{"WARN", "ERROR"} {
		if strings.Contains(app.stdout.String(), problem) {
			t.Errorf("log = %s, want nothing unusual", app.stdout)
		}
	}
	// Postgres notices a closed connection a moment later.
	waitFor(t, "the database connections to close", func() bool { return connections(t, url) == 0 })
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
	time.Sleep(500 * time.Millisecond) // much longer than a job takes to start
	app.stop()
	if strings.Contains(app.stdout.String(), subject) {
		t.Errorf("a job ran: %s", app.stdout)
	}

	app = startServe(t)
	waitFor(t, "the mail", func() bool { return strings.Contains(app.stdout.String(), subject) })
	app.stop()
}

// Two instances overlap when one fails to stop. The second must not work jobs.
func TestRunServeOnABusyPortRunsNoJobs(t *testing.T) {
	pool := testkit.Database(t)
	h, _ := newTestApp(t, "development", pool)
	testkit.Client(t, h).Post("/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	setEnv(t, "PORT", port)
	t.Setenv("DATABASE_URL", pool.Config().ConnString())
	var stdout, stderr buffer
	if code := run(t.Context(), []string{"serve"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "address already in use") {
		t.Errorf("run = %d, %q; want 1 and the reason", code, stderr.String())
	}
	var state string
	var clients int
	err = pool.QueryRow(t.Context(), "SELECT state, (SELECT count(*) FROM river_leader) FROM river_job").Scan(&state, &clients)
	if err != nil || state != "available" || clients != 0 || stdout.String() != "" {
		t.Errorf("job is %s with %d job clients, %v, output %q; want it untouched", state, clients, err, stdout.String())
	}
}

func TestRunServeChecksTheMailServer(t *testing.T) {
	setEnv(t, "SMTP_URL", "smtp://user:s3cret/x@mail.example.com")
	var stdout, stderr buffer
	code := run(t.Context(), []string{"serve"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "SMTP_URL must") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("run = %d, %q; want 1 and the reason without the password", code, stderr.String())
	}
}

func TestClosePoolDoesNotWaitForever(t *testing.T) {
	pool := testkit.Database(t)
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	var logged buffer
	start := time.Now()
	closePool(pool, slog.New(slog.NewTextHandler(&logged, nil)))
	if took := time.Since(start); took > 4*time.Second || !strings.Contains(logged.String(), "level=WARN") {
		t.Errorf("closePool took %v and logged %q, want a warning soon", took, logged.String())
	}
}

// connections counts the clients of the database at url, itself not included.
func connections(t *testing.T, url string) int {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var n int
	err = conn.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunServeNeedsTheDatabase(t *testing.T) {
	setEnv(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable")
	t.Setenv("PORT", "18082")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"serve"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "cannot reach the database") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("run = %d, %q; want 1 and the reason without the password", code, stderr.String())
	}
	if stdout.Len() > 0 {
		t.Errorf("the server started: %s", stdout.String())
	}
}

func TestRunServeNeedsEnv(t *testing.T) {
	for name, clear := range map[string]func(){
		"unset": func() { os.Unsetenv("ENV") },
		"empty": func() { os.Setenv("ENV", "") },
	} {
		t.Run(name, func(t *testing.T) {
			setEnv(t, "PORT", "18081")
			clear() // setEnv restores it after the test
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			var stdout, stderr bytes.Buffer
			code := run(ctx, []string{"serve"}, &stdout, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), "ENV must be") {
				t.Errorf("run = %d, %q; want 1 and the reason", code, stderr.String())
			}
			if stdout.Len() > 0 {
				t.Errorf("the server started: %s", stdout.String())
			}
		})
	}
}

func TestRunMigrate(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	command := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
			t.Fatalf("run(%q) = %d, %q; want 0", args, code, stderr.String())
		}
		return stdout.String()
	}

	pending := command("migrate", "--status")
	if !strings.HasPrefix(pending, "00001_base.sql\n") || !strings.Contains(pending, "\nriver 001\n") {
		t.Errorf("status = %q, want one pending name per line", pending)
	}
	if applied := command("migrate"); applied != pending {
		t.Errorf("migrate printed %q, want %q", applied, pending)
	}
	if out := command("migrate"); out != "nothing to apply\n" {
		t.Errorf("second migrate printed %q", out)
	}
	if out := command("migrate", "--status"); out != "" {
		t.Errorf("status after migrate = %q, want nothing", out)
	}
}

func TestRunMigrateExitsOneWhenItFails(t *testing.T) {
	setEnv(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable")
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"migrate"}, io.Discard, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "cannot reach the database") || strings.Contains(stderr.String(), "s3cret") {
		t.Errorf("run = %d, %q; want 1 and the reason without the password", code, stderr.String())
	}
}

// setEnv gives the app valid settings, apart from a developer's .env.
func setEnv(t *testing.T, name, value string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for k, v := range map[string]string{
		"ENV":          "test",
		"DATABASE_URL": "postgres://app:app@127.0.0.1:55432/app",
		"BASE_URL":     "http://127.0.0.1:8080",
		"MAIL_FROM":    "app@example.com",
		"SMTP_URL":     "",
		name:           value,
	} {
		t.Setenv(k, v)
	}
}

func TestEnvironmentWinsOverDotEnv(t *testing.T) {
	t.Setenv("APP_TEST_SET", "real")
	t.Setenv("APP_TEST_EMPTY", "")
	getenv := withFallback(map[string]string{"APP_TEST_SET": "file", "APP_TEST_EMPTY": "file", "APP_TEST_UNSET": "file"})

	for name, want := range map[string]string{"APP_TEST_SET": "real", "APP_TEST_EMPTY": "", "APP_TEST_UNSET": "file"} {
		if got := getenv(name); got != want {
			t.Errorf("getenv(%s) = %q, want %q", name, got, want)
		}
	}
}

func TestExampleSettingsAreValid(t *testing.T) {
	example, err := config.ReadDotEnv("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(func(k string) string { return example[k] }); err != nil {
		t.Error(err)
	}
}
