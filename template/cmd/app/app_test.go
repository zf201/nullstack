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
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/testkit"
)

func TestHandlerAnswersHealth(t *testing.T) {
	h := newHandler("v1", authenticator("test"), nil, slog.New(slog.DiscardHandler))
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
	h := newHandler("v1", authenticator("development"), testkit.Database(t), slog.New(slog.DiscardHandler))
	client := testkit.Client(t, h)
	client.Post("/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)
	if got := client.Get("/api/customers").Want(http.StatusOK).Body; !strings.Contains(string(got), "ana@example.com") {
		t.Errorf("list = %s, want the new customer", got)
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"serve", "extra"}, {"migrate", "--nope"}} {
		var stderr bytes.Buffer
		code := run(context.Background(), args, &bytes.Buffer{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "serve") {
			t.Errorf("run(%q) = %d, %q; want 2 and the valid commands", args, code, stderr.String())
		}
	}
}

func TestRunServeStopsCleanly(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	l.Close()

	url := testkit.EmptyDatabase(t)
	setEnv(t, "PORT", port)
	t.Setenv("DATABASE_URL", url)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	exited := make(chan int, 1)
	go func() { exited <- run(ctx, []string{"serve"}, io.Discard, &stderr) }()

	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("serve never listened on " + addr)
		}
	}
	if n := connections(t, url); n == 0 {
		t.Error("serve did not open the database")
	}
	cancel()

	select {
	case code := <-exited:
		if code != 0 {
			t.Errorf("run = %d, %q; want 0", code, stderr.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not stop")
	}
	// Postgres notices a closed connection a moment later.
	for deadline := time.Now().Add(2 * time.Second); connections(t, url) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("serve left database connections open")
		}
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
