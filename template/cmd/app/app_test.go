package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// builtWeb stands in for the web app, which need not be built for these tests.
var builtWeb = fstest.MapFS{
	"index.html":       {Data: []byte("<!doctype html>")},
	"assets/app-x1.js": {Data: []byte("run()")},
}

// testProxySecret is a PROXY_SECRET, which only production looks at.
const testProxySecret = "s3cret-0123456789-0123456789-0123456789"

func newTestApp(t *testing.T, env string, pool *pgxpool.Pool) http.Handler {
	t.Helper()
	cfg := config.Config{Env: env, BaseURL: "http://127.0.0.1:8080", MailFrom: "app@example.com", ProxySecret: testProxySecret}
	h, _, err := newApp(cfg, pool, mail.NewConsole(io.Discard), testCache(t), builtWeb, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHandlerRoutes(t *testing.T) {
	h := newTestApp(t, "test", testkit.Database(t))
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/health", http.StatusOK},
		{"POST", "/health", http.StatusMethodNotAllowed},
		{"GET", "/customers", http.StatusOK},
		{"POST", "/customers", http.StatusMethodNotAllowed},
		{"GET", "/assets/app-x1.js", http.StatusOK},
		{"GET", "/assets/missing.js", http.StatusNotFound},
		{"GET", "/api", http.StatusTemporaryRedirect},
		{"GET", "/api/", http.StatusNotFound},
		{"GET", "/api/nope", http.StatusNotFound},
		{"GET", "/api/customers.json", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.status)
		}
		if strings.HasPrefix(c.path, "/api/") && !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Errorf("%s %s body = %s, want a problem", c.method, c.path, rec.Body)
		}
		html := strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html")
		if page := c.method == "GET" && c.path == "/customers"; html != page && rec.Code != http.StatusTemporaryRedirect {
			t.Errorf("%s %s: answered HTML = %t, want %t", c.method, c.path, html, page)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	pool := testkit.Database(t)
	for env, hsts := range map[string]string{"production": "max-age=31536000", "development": "", "test": ""} {
		client := testkit.Client(t, newTestApp(t, env, pool)).With(httpx.ProxySecretHeader, testProxySecret)
		for _, c := range []struct {
			method, path string
			status       int
		}{
			{"GET", "/health", http.StatusOK},
			{"GET", "/customers", http.StatusOK},
			{"GET", "/assets/app-x1.js", http.StatusOK},
			{"GET", "/assets/missing.js", http.StatusNotFound},
			{"GET", "/api/nope", http.StatusNotFound},
			{"GET", "/api//nope", http.StatusTemporaryRedirect},
			{"POST", "/health", http.StatusMethodNotAllowed},
		} {
			header := client.Do(c.method, c.path, nil).Want(c.status).Header
			if got := header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self';") {
				t.Errorf("%s %s %s: policy = %q", env, c.method, c.path, got)
			}
			for name, want := range map[string]string{
				"X-Content-Type-Options":    "nosniff",
				"Referrer-Policy":           "strict-origin-when-cross-origin",
				"Strict-Transport-Security": hsts,
			} {
				if got := header.Get(name); got != want {
					t.Errorf("%s %s %s: %s = %q, want %q", env, c.method, c.path, name, got, want)
				}
			}
		}
	}
}

func TestAllowedOriginsReachTheAPI(t *testing.T) {
	cfg := config.Config{Env: "test", BaseURL: "http://127.0.0.1:8080", MailFrom: "app@example.com", AllowedOrigins: []string{"https://app.example.com"}}
	h, _, err := newApp(cfg, testkit.Database(t), mail.NewConsole(io.Discard), testCache(t), builtWeb, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/api/nothing": "https://app.example.com", "/health": ""} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Origin", "https://app.example.com")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("%s: allowed origin = %q, want %q", path, got, want)
		}
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"serve", "extra"}, {"serve", "--no-jobs", "extra"}, {"migrate", "--nope"}, {"openapi", "extra"}, {"job"}, {"job", "run", "a", "extra"}, {"backup", "extra"},
		{"check", "extra"}, {"status"}, {"status", "--json", "extra"}, {"backup", "--keep"}, {"backup", "--keep", ""}, {"backup", "--deploy"}, {"backup", "--deploy", "--keep"}, {"backup", "--keep", "--status"}} {
		var stderr bytes.Buffer
		code := run(context.Background(), args, &bytes.Buffer{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "serve") {
			t.Errorf("run(%q) = %d, %q; want 2 and the valid commands", args, code, stderr.String())
		}
	}
}

// stopTimeout is the longest that the app may take to stop.
const stopTimeout = settings.ShutdownTimeout + settings.JobShutdownTimeout + settings.JobInterruptTimeout + settings.DatabaseCloseTimeout

// serving is a running "app serve".
type serving struct {
	addr   string
	stdout *testkit.Buffer
	stop   func() // as SIGTERM does; checks that the app exits with 0
}

func startServe(t *testing.T, args ...string) serving {
	t.Helper()
	return startServeAt(t, freePort(t), args...)
}

// startServeAt waits for the app's own word that it listens: another one may have the
// port too.
func startServeAt(t *testing.T, port string, args ...string) serving {
	t.Helper()
	t.Setenv("PORT", port)
	addr := net.JoinHostPort("127.0.0.1", port)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var stdout, stderr testkit.Buffer
	exited := make(chan int, 1)
	go func() { exited <- run(ctx, append([]string{"serve"}, args...), &stdout, &stderr) }()
	log := stdout.String
	if path := os.Getenv("LOG_FILE"); path != "" {
		log = func() string { content, _ := os.ReadFile(path); return string(content) }
	}
	waitFor(t, "serve to listen on "+addr, func() bool {
		if len(exited) > 0 {
			t.Fatalf("serve ended: %s", stderr.String())
		}
		return strings.Contains(log(), `"msg":"listening"`)
	})
	return serving{addr, &stdout, func() {
		t.Helper()
		cancel()
		select {
		case code := <-exited:
			if code != 0 || stderr.String() != "" {
				t.Errorf("run = %d, %q; want 0", code, stderr.String())
			}
		case <-time.After(stopTimeout + 5*time.Second):
			t.Fatal("serve did not stop")
		}
	}}
}

// freePort returns a port on which nothing listens.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	// Long, because pg_dump runs in Docker here, maybe while everything is compiled.
	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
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
	// A cache in the database may warn on a slow machine, and has tests of its own.
	useCache(t, "memory", "")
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

func TestRunServeWarnsOnceAboutPendingMigrations(t *testing.T) {
	url := migratedDatabase(t)
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	// As if a new version of the app brought this one.
	if _, err := conn.Exec(t.Context(), "DELETE FROM goose_db_version WHERE version_id = 3"); err != nil {
		t.Fatal(err)
	}
	setEnv(t, "DATABASE_URL", url)
	useCache(t, "memory", "")

	app := startServe(t)
	res, err := http.Get("http://" + app.addr + "/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	app.stop()
	log := app.stdout.String()
	if res.StatusCode != http.StatusOK || strings.Count(log, `"level":"WARN"`) != 1 || !strings.Contains(log, `"00003_cache_entries.sql"`) {
		t.Errorf("health = %d, log = %s; want 200 and one warning that names the migration", res.StatusCode, log)
	}
}

func TestRunServeNeedsAWritableLogFile(t *testing.T) {
	setEnv(t, "LOG_FILE", filepath.Join(t.TempDir(), "s3cret", "app.log"))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second) // if it serves after all
	defer cancel()
	var stdout, stderr testkit.Buffer
	code := run(ctx, []string{"serve"}, &stdout, &stderr)
	if want := "LOG_FILE cannot be opened: no such file or directory\n"; code != 1 || stderr.String() != want {
		t.Errorf("run = %d, %q; want 1 and %q", code, stderr.String(), want)
	}
	if stdout.String() != "" {
		t.Errorf("output = %q, want none", stdout.String())
	}
}

func TestRunServeLogsWhyItEnded(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	_, busyPort, _ := net.SplitHostPort(busy.Addr().String())
	migrated := migratedDatabase(t)

	for name, c := range map[string]struct{ setting, value, reason string }{
		"port taken":        {"PORT", busyPort, "address already in use"},
		"no database":       {"DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable", "cannot reach the database"},
		"not migrated":      {"DATABASE_URL", testkit.EmptyDatabase(t), "start jobs"},
		"bad database URL":  {"DATABASE_URL", "postgres://app:12/s3cret@127.0.0.1:1/app", "percent-encoded"},
		"wrong mail server": {"SMTP_URL", "smtp://user:s3cret/x@mail.example.com", "SMTP_URL must"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.setting == "SMTP_URL" && !settings.UsesSMTP {
				t.Skip("settings.UsesSMTP is false")
			}
			setEnv(t, "DATABASE_URL", migrated)
			t.Setenv("PORT", freePort(t))
			t.Setenv(c.setting, c.value)
			path := filepath.Join(t.TempDir(), "app.log")
			t.Setenv("LOG_FILE", path)

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second) // if it serves after all
			defer cancel()
			var stdout, stderr testkit.Buffer
			code := run(ctx, []string{"serve"}, &stdout, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), c.reason) || strings.Count(stderr.String(), "\n") != 1 {
				t.Errorf("run = %d, %q; want 1 and the reason, once", code, stderr.String())
			}
			if stdout.String() != "" {
				t.Errorf("output = %q, want none", stdout.String())
			}
			logged, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var entries []string
			for line := range strings.Lines(string(logged)) {
				if strings.Contains(line, `"msg":"app stopped"`) {
					entries = append(entries, line)
				}
			}
			if len(entries) != 1 || !strings.Contains(entries[0], `"level":"ERROR"`) || !strings.Contains(entries[0], c.reason) {
				t.Errorf("log file = %s, want one error entry with %q", logged, c.reason)
			}
			if strings.Contains(string(logged), "s3cret") {
				t.Errorf("log file shows the password: %s", logged)
			}
		})
	}
}

func TestRunServeChecksTheMailServer(t *testing.T) {
	if !settings.UsesSMTP {
		t.Skip("settings.UsesSMTP is false")
	}
	setEnv(t, "SMTP_URL", "smtp://user:s3cret/x@mail.example.com")
	var stdout, stderr testkit.Buffer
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
	var logged testkit.Buffer
	start := time.Now()
	closePool(pool, slog.New(slog.NewTextHandler(&logged, nil)), 50*time.Millisecond)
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
	logFile := filepath.Join(t.TempDir(), "app.log")
	t.Setenv("LOG_FILE", logFile) // which only serve writes to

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
	if _, err := os.Stat(logFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("migrate touched the log file: %v", err)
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

// Whoever may only read asks the server for these too, so they say nothing of the address.
func TestCommandsDoNotSayWhereTheDatabaseIs(t *testing.T) {
	changeConfig(t, func(cfg *config.Config) { cfg.Backup = nil })
	setEnv(t, "DATABASE_URL", "postgres://s3cret-user:s3cret@127.0.0.1:1/s3cret-db?sslmode=disable")
	for _, args := range [][]string{{"check"}, {"migrate"}, {"migrate", "--status"}, {"backup", "--keep", t.TempDir()}, {"serve", "--no-jobs"}} {
		var output testkit.Buffer
		code := run(t.Context(), args, &output, &output)
		if said := output.String(); code != 1 || !strings.Contains(said, "nothing answers") || strings.Contains(said, "s3cret") || strings.Contains(said, "127.0.0.1") {
			t.Errorf("%q = %d, %q; want 1 and the reason without values", args, code, said)
		}
	}
}

func TestRunOpenAPI(t *testing.T) {
	committed, err := os.ReadFile("../../api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir()) // without a .env
	for _, name := range []string{"ENV", "DATABASE_URL", "BASE_URL"} {
		t.Setenv(name, "")
	}
	logFile := filepath.Join(t.TempDir(), "app.log")
	t.Setenv("LOG_FILE", logFile)
	for range 2 {
		var stdout, stderr bytes.Buffer
		if code := run(t.Context(), []string{"openapi"}, &stdout, &stderr); code != 0 || stderr.Len() > 0 {
			t.Fatalf("run = %d, %q; want 0", code, stderr.String())
		}
		if !bytes.Equal(stdout.Bytes(), committed) {
			t.Fatal("the document is not api/openapi.json; if the API changed, run: null gen")
		}
	}
	if _, err := os.Stat(logFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("openapi touched the log file: %v", err)
	}
}

// Everyone on the internet may call these. An operation belongs here only if that is
// what it is for, such as signing in.
var publicOperations = []string{"sign-up", "sign-in", "enter-code"}

func TestOnlyTheseOperationsArePublic(t *testing.T) {
	var public []string
	for _, o := range describedAPI().Operations() {
		if o.Access == httpx.Public() {
			public = append(public, o.ID)
		}
	}
	slices.Sort(public)
	if want := slices.Sorted(slices.Values(publicOperations)); !slices.Equal(public, want) {
		t.Errorf("public operations = %q, want %q: use httpx.SignedIn(), or add it to publicOperations if everyone may call it", public, want)
	}
}

// The web app would have to check for null each time.
func TestListsInAnswersAreNeverNull(t *testing.T) {
	document, err := describedAPI().OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(document, &decoded); err != nil {
		t.Fatal(err)
	}
	lists := 0
	var check func(place string, value any)
	check = func(place string, value any) {
		schema, _ := value.(map[string]any)
		if types, ok := schema["type"].([]any); ok && slices.Contains(types, "array") {
			t.Errorf(`%s can be null: add nullable:"false" to its tag in Go, and return an empty list`, place)
		}
		if schema["type"] == "array" {
			lists++
		}
		for name, inside := range schema {
			check(place+"."+name, inside)
		}
	}
	check("the API", decoded)
	if lists == 0 {
		t.Error("found no list, so nothing was checked")
	}
}

func TestRunServeLogsToTheFile(t *testing.T) {
	setEnv(t, "DATABASE_URL", migratedDatabase(t))
	t.Setenv("ENV", "development")
	path := filepath.Join(t.TempDir(), "app.log")
	t.Setenv("LOG_FILE", path)

	app := startServe(t)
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

func TestRunRoutes(t *testing.T) {
	t.Chdir(t.TempDir()) // without a .env
	for _, name := range []string{"ENV", "DATABASE_URL", "BASE_URL"} {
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
	for _, row := range got {
		if len(row) < 4 || !strings.HasPrefix(row[1], "/api/") {
			t.Errorf("line %q; want a method, a path, an operation and who may call it", row)
		}
	}
	if !slices.IsSortedFunc(got, func(a, b []string) int { return strings.Compare(a[1], b[1]) }) {
		t.Errorf("routes = %s, want them sorted by path", stdout.String())
	}
}

// testKey is an APP_KEY.
const testKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// setEnv gives the app valid settings, apart from a developer's .env.
func setEnv(t *testing.T, name, value string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for k, v := range map[string]string{
		"ENV":          "test",
		"DATABASE_URL": "postgres://app:app@127.0.0.1:5432/app",
		"BASE_URL":     "http://127.0.0.1:8080",
		"APP_KEY":      testKey,
		"SMTP_URL":     "",
		"MAIL_API_KEY": "",
		"LOG_FILE":     "",
		"REDIS_URL":    "redis://127.0.0.1:1", // if settings.go wants one, the app runs without it
		// Without a bucket there are no backups.
		"BACKUP_ENDPOINT":   "",
		"BACKUP_REGION":     "",
		"BACKUP_BUCKET":     "",
		"BACKUP_ACCESS_KEY": "",
		"BACKUP_SECRET_KEY": "",
		name:                value,
	} {
		t.Setenv(k, v)
	}
}

// changeConfig changes what the app reads, so that a test does not depend on what
// settings.go says.
func changeConfig(t *testing.T, change func(*config.Config)) {
	t.Helper()
	before := loadConfig
	t.Cleanup(func() { loadConfig = before })
	loadConfig = func() (config.Config, error) {
		cfg, err := before()
		if err == nil {
			change(&cfg)
		}
		return cfg, err
	}
}

func TestExampleSettingsAreValid(t *testing.T) {
	example, err := config.ReadDotEnv("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	if example["APP_KEY"] != "" {
		t.Error("the example has an APP_KEY, which every project would share")
	}
	example["APP_KEY"] = testKey // as null new and null dev do
	if _, err := config.Load(func(k string) string { return example[k] }); err != nil {
		t.Error(err)
	}
}
