package main

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// command runs the app once.
func command(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, problems testkit.Buffer
	code = run(t.Context(), args, &out, &problems)
	return code, out.String(), problems.String()
}

func executeSQL(t *testing.T, url, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

// The kernel gives a process connections from the moment it listens. So it does that only
// when it can answer them: until then all of them go to the old version.
func TestServeListensOnlyWhenItCanAnswer(t *testing.T) {
	url := migratedDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	useCache(t, "memory", "")
	lock, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close(context.Background())
	if _, err := lock.Exec(t.Context(), "BEGIN; LOCK TABLE goose_db_version"); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	t.Setenv("PORT", port)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stdout, stderr testkit.Buffer
	exited := make(chan int, 1)
	go func() { exited <- run(ctx, []string{"serve", "--no-jobs"}, &stdout, &stderr) }()
	waitFor(t, "serve to wait for the lock", func() bool {
		if len(exited) > 0 {
			t.Fatalf("serve ended: %s", stderr.String())
		}
		var waits bool
		if err := lock.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_locks WHERE relation = 'goose_db_version'::regclass AND NOT granted)").Scan(&waits); err != nil {
			t.Fatal(err)
		}
		return waits
	})
	if conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", port)); err == nil {
		conn.Close()
		t.Error("it takes connections before it can answer them")
	}
	if _, err := lock.Exec(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "serve to listen", func() bool { return strings.Contains(stdout.String(), `"msg":"listening"`) })
	cancel()
	if code := <-exited; code != 0 {
		t.Errorf("serve = %d, %s", code, stderr.String())
	}
}

// As during a deploy: the new version takes the port while the old one still has it, and
// then the old one stops.
func TestProductionSharesThePortAndRefusesStrangers(t *testing.T) {
	setEnv(t, "DATABASE_URL", migratedDatabase(t))
	useCache(t, "memory", "")
	changeConfig(t, func(cfg *config.Config) { cfg.Env, cfg.ProxySecret = "production", testProxySecret })
	previous := startServe(t)
	_, port, _ := net.SplitHostPort(previous.addr)
	next := startServeAt(t, port, "--no-jobs")
	previous.stop()

	ask := func(path string, secrets ...string) int {
		t.Helper()
		r, err := http.NewRequest("GET", "http://"+previous.addr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Forwarded-For", "203.0.113.7")
		r.Header[httpx.ProxySecretHeader] = secrets
		res, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for _, c := range []struct {
		path    string
		secrets []string
		want    int
	}{
		{"/health", nil, http.StatusOK},
		{"/api/customers", nil, http.StatusForbidden},
		{"/api/nope", []string{testProxySecret, "made up"}, http.StatusForbidden},
		{"/api/nope", []string{"made up", testProxySecret}, http.StatusNotFound},
	} {
		if got := ask(c.path, c.secrets...); got != c.want {
			t.Errorf("GET %s with %d secrets = %d, want %d", c.path, len(c.secrets), got, c.want)
		}
	}
	next.stop()
	all := previous.stdout.String() + next.stdout.String()
	if strings.Contains(all, testProxySecret) || strings.Contains(all, "made up") {
		t.Errorf("the log shows a secret: %s", all)
	}
	// What a stranger asked for is no request of the app.
	if strings.Count(all, `"msg":"request"`) != 1 || strings.Contains(all, "X-Forwarded-For") {
		t.Errorf("log = %s, want only the request that was let in", all)
	}
}

func TestRunCheck(t *testing.T) {
	const wrongDatabase = "postgres://s3cret-user:s3cret@127.0.0.1:1/s3cret-db?sslmode=disable"
	empty := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", empty)
	dir := t.TempDir()
	t.Setenv("LOG_FILE", filepath.Join(dir, "app.log"))
	if code, stdout, stderr := command(t, "check"); code != 0 || !strings.Contains(stdout, "valid") || stderr != "" {
		t.Errorf("check = %d, %q, %q; want 0", code, stdout, stderr)
	}
	// It changes nothing, not even in a database without tables.
	if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
		t.Errorf("check made %v, %v", left, err)
	}
	conn, err := pgx.Connect(t.Context(), empty)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	var tables int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("check made %d tables, %v", tables, err)
	}

	for name, c := range map[string]struct{ setting, value, want string }{
		"a wrong setting":     {"BASE_URL", "s3cret", "BASE_URL must be"},
		"no database":         {"DATABASE_URL", wrongDatabase, "nothing answers"},
		"no log folder":       {"LOG_FILE", filepath.Join(dir, "s3cret", "app.log"), "LOG_FILE cannot be opened: no such file or directory"},
		"a wrong mail server": {"SMTP_URL", "smtp://user:s3cret/x@mail.example.com", "SMTP_URL must"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.setting == "SMTP_URL" && !settings.UsesSMTP {
				t.Skip("settings.UsesSMTP is false")
			}
			t.Setenv(c.setting, c.value)
			code, stdout, stderr := command(t, "check")
			if code != 1 || stdout != "" || !strings.Contains(stderr, c.want) || strings.Contains(stderr, "s3cret") {
				t.Errorf("check = %d, %q, %q; want 1 and %q without the value", code, stdout, stderr, c.want)
			}
		})
	}
}

// statusOf also checks that nothing is missing: other programs read these names.
func statusOf(t *testing.T) (s status) {
	t.Helper()
	code, stdout, stderr := command(t, "status", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("status = %d, %q; want 0 whatever is wrong", code, stderr)
	}
	var names map[string]any
	if err := json.Unmarshal([]byte(stdout), &names); err != nil {
		t.Fatalf("%s: %v", stdout, err)
	}
	for _, name := range []string{"version", "pendingMigrations", "failedJobs24h", "lastBackup", "backupProblem", "database", "tables"} {
		if _, ok := names[name]; !ok {
			t.Errorf("%s has no %s", stdout, name)
		}
	}
	if names["pendingMigrations"] == nil {
		t.Errorf("%s has null for a list", stdout)
	}
	if strings.Contains(stdout, "s3cret") {
		t.Errorf("status shows a value: %s", stdout)
	}
	if err := json.Unmarshal([]byte(stdout), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRunStatus(t *testing.T) {
	url := migratedDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	if s := statusOf(t); s.Version != version || s.Database != "ok" || len(s.PendingMigrations) != 0 || s.FailedJobs24h != 0 || s.LastBackup != nil || s.BackupProblem != "" || !slices.Contains(s.Tables, "goose_db_version") || !slices.Contains(s.Tables, "river_job") {
		t.Errorf("status = %+v, want nothing wrong", s)
	}
	executeSQL(t, url, `CREATE TABLE "order" (id int)`)
	if s := statusOf(t); !slices.Contains(s.Tables, `"order"`) { // as SQL needs it
		t.Errorf("tables = %q", s.Tables)
	}
	executeSQL(t, url, "DELETE FROM goose_db_version WHERE version_id = 3")
	executeSQL(t, url, "INSERT INTO river_job (kind, args, max_attempts, state, attempted_at, finalized_at) VALUES ('x', '{}', 3, 'discarded', now(), now())")
	if s := statusOf(t); len(s.PendingMigrations) != 1 || s.PendingMigrations[0] != "00003_cache_entries.sql" || s.FailedJobs24h != 1 || s.Database != "ok" {
		t.Errorf("status = %+v, want the migration and the job", s)
	}
	t.Setenv("DATABASE_URL", "postgres://s3cret-user:s3cret@127.0.0.1:1/s3cret-db?sslmode=disable")
	if s := statusOf(t); !strings.Contains(s.Database, "nothing answers") {
		t.Errorf("status = %+v, want that the database does not answer", s)
	}
	if s := statusOf(t); s.Tables != nil { // else the server would believe that all are gone
		t.Errorf("status = %+v, want tables that are not known", s)
	}
	t.Setenv("DATABASE_URL", testkit.Database(t).Config().ConnString())
	if s := statusOf(t); s.Database != "ok" || s.Tables == nil {
		t.Errorf("status of an empty database = %+v, want a list", s)
	}
	t.Setenv("BASE_URL", "s3cret")
	if s := statusOf(t); !strings.Contains(s.Database, "BASE_URL") || !strings.Contains(s.Database, "app check") {
		t.Errorf("status = %+v, want the name of the wrong setting", s)
	}
}

func TestRunStatusOfBackups(t *testing.T) {
	storage := useBackups(t, migratedDatabase(t))
	if s := statusOf(t); s.LastBackup != nil || s.BackupProblem != "there is no backup of this app yet" {
		t.Errorf("status = %+v, want that there is no backup", s)
	}
	if code, _, stderr := command(t, "backup"); code != 0 {
		t.Fatal(stderr)
	}
	if s := statusOf(t); s.BackupProblem != "" || s.LastBackup == nil || time.Since(*s.LastBackup) > time.Minute {
		t.Errorf("status = %+v, want the backup of now", s)
	}
	storage.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>no access to s3cret-bucket</Message></Error>")
		return true
	}
	if s := statusOf(t); s.LastBackup != nil || !strings.Contains(s.BackupProblem, "403 Forbidden AccessDenied") {
		t.Errorf("status = %+v, want what the storage answered", s)
	}
}

func TestRunBackupKeep(t *testing.T) {
	url := migratedDatabase(t)
	storage := useBackups(t, url)
	folder := filepath.Join(t.TempDir(), "backups")
	files := func() (names []string) {
		t.Helper()
		entries, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			info, err := e.Info()
			if err != nil || info.Mode() != fs.FileMode(0o600) {
				t.Errorf("%s has mode %v, %v; want that only its owner can read it", e.Name(), info.Mode(), err)
			}
			names = append(names, e.Name())
		}
		return names
	}
	code, stdout, stderr := command(t, "backup", "--keep", folder)
	kept := files()
	if code != 0 || stderr != "" || len(kept) != 1 || !regexp.MustCompile(`^\d{8}T\d{6}Z-dev\.by-hand\.dump$`).MatchString(kept[0]) {
		t.Fatalf("keep = %d, %q, and the folder has %q", code, stderr, kept)
	}
	uploaded := storage.Files()
	if len(uploaded) != 1 || !strings.HasPrefix(uploaded[0], "other/") || !strings.Contains(stdout, "kept "+filepath.Join(folder, kept[0])) || !strings.Contains(stdout, "made "+uploaded[0]) {
		t.Errorf("keep printed %q, and the storage has %q", stdout, uploaded)
	}

	// The file stays if only the upload fails.
	storage.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		testkit.StorageError(w, http.StatusForbidden, "InvalidAccessKeyId")
		return true
	}
	time.Sleep(time.Second) // the name has the second
	code, _, stderr = command(t, "backup", "--keep", folder)
	if code != 1 || !strings.Contains(stderr, "is in the folder, but its upload failed") || !strings.Contains(stderr, "InvalidAccessKeyId") || len(files()) != 2 {
		t.Errorf("keep without the storage = %d, %q, and the folder has %q", code, stderr, files())
	}

	// Without backups it needs no storage. A deploy keeps the first and the last of one version,
	// says what it deletes, and leaves those of a person alone.
	changeConfig(t, func(cfg *config.Config) { cfg.Backup = nil })
	time.Sleep(time.Second)
	if code, stdout, stderr := command(t, "backup", "--keep", folder); code != 0 || strings.Contains(stdout, "made") || len(files()) != 3 {
		t.Errorf("keep without backups = %d, %q, %q", code, stdout, stderr)
	}
	for _, name := range []string{"20200101T000000Z-dev.dump", "20200102T000000Z-dev.dump"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, stdout, stderr := command(t, "backup", "--deploy", folder); code != 0 || !strings.Contains(stdout, "deleted "+filepath.Join(folder, "20200102T000000Z-dev.dump")+",") || len(files()) != 5 {
		t.Errorf("a deploy = %d, %q, %q", code, stdout, stderr)
	}
	t.Setenv("DATABASE_URL", "postgres://s3cret-user:s3cret@127.0.0.1:1/s3cret-db?sslmode=disable")
	if code, _, stderr := command(t, "backup", "--keep", folder); code != 1 || !strings.Contains(stderr, "nothing answers") || strings.Contains(stderr, "s3cret") || len(files()) != 5 {
		t.Errorf("keep without a database = %d, %q", code, stderr)
	}
}

// breakingDatabase passes everything on to the database, until somebody asks for a
// migration: then the connection breaks.
func breakingDatabase(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	behind := u.Host
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", behind)
			if err != nil {
				client.Close()
				return
			}
			go func() {
				io.Copy(client, server)
				client.Close()
			}()
			go func() {
				defer server.Close()
				buffer := make([]byte, 64<<10)
				for {
					n, err := client.Read(buffer)
					if err != nil {
						return
					}
					if strings.Contains(string(buffer[:n]), "goose_db_version") {
						client.(*net.TCPConn).SetLinger(0) // so that it is a reset
						client.Close()
						return
					}
					server.Write(buffer[:n])
				}
			}()
		}
	}()
	u.Host = l.Addr().String()
	return u.String()
}

func TestMigrateDoesNotSayWhereTheDatabaseWas(t *testing.T) {
	setEnv(t, "DATABASE_URL", breakingDatabase(t, migratedDatabase(t)))
	for _, args := range [][]string{{"migrate"}, {"migrate", "--status"}} {
		code, stdout, stderr := command(t, args...)
		if code != 1 || !strings.Contains(stderr, "the connection broke") || strings.Contains(stdout+stderr, "127.0.0.1") {
			t.Errorf("%q = %d, %q, %q; want 1 and the reason without the address", args, code, stdout, stderr)
		}
	}
}
