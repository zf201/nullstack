package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

// testKey is an APP_KEY.
const testKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// setEnv gives valid settings, so that no .env is read or made.
func setEnv(t *testing.T, name, value string) {
	t.Helper()
	for k, v := range map[string]string{
		"ENV":          "test",
		"DATABASE_URL": "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable",
		"BASE_URL":     "http://app.localhost",
		"APP_KEY":      testKey,
		"SMTP_URL":     "smtp://mail.example.com",
		"MAIL_API_KEY": "key",
		"REDIS_URL":    "redis://127.0.0.1:1",
	} {
		t.Setenv(k, v)
	}
	// Without a bucket there are no backups. An empty one would win over the file of null backup.
	for _, k := range []string{"BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY"} {
		t.Setenv(k, "")
		os.Unsetenv(k) // restored after the test by Setenv
	}
	t.Setenv(name, value)
}

// inProduction makes the settings of a test those of production, which may need more of
// settings.go than a project has set.
func inProduction(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { loadConfig = config.Load })
	loadConfig = func(getenv func(string) string) (config.Config, error) {
		cfg, err := config.Load(getenv)
		cfg.Env = "production"
		return cfg, err
	}
}

func TestResetRefusesRemote(t *testing.T) {
	setEnv(t, "DATABASE_URL", "postgres://app:s3cret@db.example.com/shop")
	for _, args := range [][]string{{"db", "reset", "--yes"}, {"db", "up"}, {"db", "migrate"}, {"db", "shell"}} {
		code, _, stderr := runIn(t, t.TempDir(), args...)
		if code != 1 || !strings.Contains(stderr, "only works on a local database") || strings.Contains(stderr, "s3cret") {
			t.Errorf("run(%q) = %d, %q; want 1 and a refusal without the password", args, code, stderr)
		}
	}
}

// Without a port, PGPORT or the usual port of Postgres would decide whose data
// is deleted. The one here leads nowhere.
func TestDatabaseCommandsNeedThePort(t *testing.T) {
	setEnv(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1/app")
	t.Setenv("PGPORT", "1")
	for _, args := range [][]string{{"db", "reset", "--yes"}, {"db", "up"}, {"db", "migrate"}, {"db", "shell"}} {
		code, _, stderr := runIn(t, t.TempDir(), args...)
		if code != 1 || !strings.Contains(stderr, "DATABASE_URL") || !strings.Contains(stderr, "the port") || strings.Contains(stderr, "s3cret") {
			t.Errorf("run(%q) = %d, %q; want 1 and the port asked for, without the password", args, code, stderr)
		}
	}
}

// An export left over from another project would lead to that one's database.
func TestAnotherDatabaseInTheEnvironmentIsRefused(t *testing.T) {
	theirs := testkit.EmptyDatabase(t)
	const own = "postgres://app:s3cret@127.0.0.1:1/shop?sslmode=disable"
	commands := [][]string{{"db", "reset", "--yes"}, {"db", "up"}, {"db", "migrate"}, {"db", "shell"}, {"dev"}}

	setEnv(t, "DATABASE_URL", theirs)
	root := t.TempDir()
	write(t, root, ".env", "DATABASE_URL="+own+"\n")
	local, err := db.ParseLocal(theirs)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range commands {
		code, _, stderr := runIn(t, root, args...)
		for _, want := range []string{"shop on 127.0.0.1:1", local.Name + " on 127.0.0.1:" + local.Port, "unset DATABASE_URL", ".env"} {
			if code != 1 || !strings.Contains(stderr, want) {
				t.Errorf("run(%q) = %d, %q; want 1 and %q", args, code, stderr, want)
			}
		}
		if strings.Contains(stderr, "s3cret") {
			t.Errorf("run(%q) shows a password: %q", args, stderr)
		}
	}
	pool, err := db.Open(t.Context(), theirs)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("the other database has %d tables, %v; want it untouched", tables, err)
	}
}

func TestDatabaseOfTheEnvironment(t *testing.T) {
	const own = "postgres://app:s3cret@127.0.0.1:1/shop"
	for name, c := range map[string]struct {
		dotEnv, exported string
		refused          bool
	}{
		"only in .env":          {"DATABASE_URL=" + own, "", false},
		"the same":              {"DATABASE_URL=" + own, own, false},
		"the same, other login": {"DATABASE_URL=" + own, "postgres://ana:x@127.0.0.1:1/shop?sslmode=disable", false},
		"other name":            {"DATABASE_URL=" + own, "postgres://app:s3cret@127.0.0.1:1/blog", true},
		"other port":            {"DATABASE_URL=" + own, "postgres://app:s3cret@127.0.0.1:2/shop", true},
		"other host":            {"DATABASE_URL=" + own, "postgres://app:s3cret@db.example.com:1/shop", true},
		"not an address":        {"DATABASE_URL=" + own, "postgres://app:12/s3cret@127.0.0.1:1/shop", true},
		"not in .env":           {"ENV=test", own, false},
		"no .env":               {"", own, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("DATABASE_URL", c.exported)
			if c.exported == "" {
				os.Unsetenv("DATABASE_URL") // restored after the test by Setenv
			}
			if c.dotEnv != "" {
				write(t, ".", ".env", c.dotEnv+"\n")
			}
			err := refuseOtherDatabase()
			if (err != nil) != c.refused {
				t.Errorf("error = %v, want one: %t", err, c.refused)
			}
			if err != nil && strings.Contains(err.Error(), "s3cret") {
				t.Errorf("error shows the password: %v", err)
			}
		})
	}
}

func TestResetQuestionNamesTheDatabase(t *testing.T) {
	got := resetQuestion(db.Local{Host: "127.0.0.1", Port: "5433", User: "ana", Password: "s3cret", Name: "shop"})
	if !strings.Contains(got, "shop") || !strings.Contains(got, "127.0.0.1:5433") || strings.Contains(got, "s3cret") {
		t.Errorf("question = %q, want the database, its host and port, and no password", got)
	}
}

func TestTakenDatabasePortIsNamed(t *testing.T) {
	setEnv(t, "ENV", "test") // its database is on port 1, where nothing answers
	for _, message := range []string{
		"Error response from daemon: driver failed programming external connectivity on endpoint shop-postgres-1 (5f0c): Bind for 127.0.0.1:21987 failed: port is already allocated",
		"Error response from daemon: Ports are not available: exposing port TCP 127.0.0.1:21987 -> 127.0.0.1:0: listen tcp4 127.0.0.1:21987: bind: address already in use",
		"Error response from daemon: failed to set up container networking: failed to bind host port 127.0.0.1:21987/tcp: address already in use",
	} {
		bin := t.TempDir()
		write(t, bin, "docker", "#!/bin/sh\necho '"+message+"' >&2\nexit 1\n")
		if err := os.Chmod(filepath.Join(bin, "docker"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		code, _, stderr := runIn(t, t.TempDir(), "db", "up")
		if code != 1 || !strings.Contains(stderr, "port 21987 is taken") || !strings.Contains(stderr, "compose.yaml") || !strings.Contains(stderr, ".env") {
			t.Errorf("db up = %d, %q; want the port and where to change it", code, stderr)
		}
	}
}

// The port, the names and the password stand in three files.
func TestStoppedDockerIsNamed(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin) // before anything calls docker: the real one would start a database
	for says, want := range map[string]string{
		"FATAL:  database files are incompatible with server": "Name the old one again",
		"Error: in 18+, these Docker images are configured":   "/var/lib/postgresql",
	} {
		program(t, bin, "docker", `case "$2" in logs) echo '`+says+`' ;; *) echo 'container exited (1)' >&2; exit 1 ;; esac`)
		if err := startDatabase(t.Context(), io.Discard, "postgres://a:b@127.0.0.1:1/a?sslmode=disable"); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "DELETES the data") {
			t.Errorf("startDatabase = %v; want %q", err, want)
		}
	}
	program(t, bin, "docker", "echo 'failed to connect to the docker API at unix:///x.sock' >&2; exit 1")
	err := startDatabase(t.Context(), io.Discard, "postgres://a:b@127.0.0.1:1/a?sslmode=disable")
	if err == nil || !strings.Contains(err.Error(), "failed to connect to the docker API") || !strings.HasSuffix(err.Error(), "\nDocker does not answer. To start it: "+startDocker(errNoAnswer)) {
		t.Errorf("error = %v, want what Docker says and how to start it", err)
	}
}

func TestDatabaseIsTheSameEverywhere(t *testing.T) {
	t.Setenv("TEST_DATABASE_URL", "")
	example, err := config.ReadDotEnv("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := testkit.ServerURL(); got != example["DATABASE_URL"] {
		t.Errorf("internal/platform/testkit/database.go has %s, but .env.example has %s", got, example["DATABASE_URL"])
	}
	local, err := db.ParseLocal(example["DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	compose := read(t, "../..", "compose.yaml")
	for _, want := range []string{
		`"` + local.Host + ":" + local.Port + `:5432"`,
		`POSTGRES_USER: "` + local.User + `"`,
		`POSTGRES_PASSWORD: "` + local.Password + `"`,
		`POSTGRES_DB: "` + local.Name + `"`,
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose.yaml has no %s, which .env.example asks for", want)
		}
	}
}

func TestResetRefusesProduction(t *testing.T) {
	setEnv(t, "DATABASE_URL", testkit.EmptyDatabase(t))
	inProduction(t)
	code, _, stderr := runIn(t, t.TempDir(), "db", "reset", "--yes")
	if code != 1 || !strings.Contains(stderr, "with ENV=production") {
		t.Errorf("run = %d, %q; want 1 and a refusal", code, stderr)
	}
}

func TestResetAsksFirst(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	setEnv(t, "DATABASE_URL", url)
	code, _, stderr := runIn(t, t.TempDir(), "db", "reset")
	if code != 1 || !strings.Contains(stderr, "--yes") {
		t.Errorf("run without a terminal = %d, %q; want 1 and the flag to use", code, stderr)
	}
	for answer, want := range map[string]bool{"y\n": true, " YES \n": true, "n\n": false, "\n": false, "": false, "yikes\n": false} {
		var out strings.Builder
		if got := confirm(t.Context(), strings.NewReader(answer), &out, "Sure?"); got != want || !strings.Contains(out.String(), "Sure?") {
			t.Errorf("confirm(%q) = %t after %q, want %t", answer, got, out.String(), want)
		}
	}

	// Ctrl+C ends the question, although nobody ever answers it.
	never, end := io.Pipe()
	defer end.Close()
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	answered := make(chan bool, 1)
	go func() { answered <- confirm(ctx, never, io.Discard, "Sure?") }()
	select {
	case got := <-answered:
		if got {
			t.Error("stopped, the question counts as answered with yes")
		}
	case <-time.After(5 * time.Second):
		t.Error("the question does not end with its context")
	}

	local, err := db.ParseLocal(url)
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runIn(t, t.TempDir(), "db", "reset", "--yes")
	if said := "✓ deleted the database " + local.Name + " on 127.0.0.1:" + local.Port + " and made it again\n"; code != 0 || !strings.HasPrefix(stdout, said) || !strings.Contains(stdout, "00001_base.sql") {
		t.Errorf("run = %d, %q, %q; want 0, %q and the migrations", code, stdout, stderr, said)
	}
	code, stdout, stderr = runIn(t, t.TempDir(), "db", "migrate")
	if code != 0 || !strings.Contains(stdout, "nothing to apply") {
		t.Errorf("migrate = %d, %q, %q; want 0 and nothing to apply", code, stdout, stderr)
	}
}

func TestDotEnvIsMadeFromTheExample(t *testing.T) {
	setEnv(t, "ENV", "")
	os.Unsetenv("ENV") // restored after the test by setEnv
	root := t.TempDir()
	write(t, root, ".env.example", "ENV=production\nAPP_KEY=\nSMTP_URL=\n")
	t.Setenv("BASE_URL", "https://app.example.com")
	_, stdout, _ := runIn(t, root, "db", "reset", "--yes")
	made := regexp.MustCompile(`^ENV=production\nAPP_KEY=[A-Za-z0-9+/]{43}=\nSMTP_URL=\n$`)
	if got := read(t, root, ".env"); !made.MatchString(got) || !strings.Contains(stdout, ".env.example") {
		t.Errorf(".env = %q after %q, want the example with a key, and a word about it", got, stdout)
	}

	write(t, root, ".env", "ENV=production\nMINE=1\n")
	_, stdout, _ = runIn(t, root, "db", "reset", "--yes")
	if got := read(t, root, ".env"); !strings.Contains(got, "MINE") || strings.Contains(stdout, ".env") {
		t.Errorf(".env = %q after %q, want it left alone", got, stdout)
	}
}

// The app would go on with connections and jobs of a database that is gone.
func TestResetRefusesWhileDevRuns(t *testing.T) {
	setEnv(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app") // where nothing answers
	root := t.TempDir()
	t.Chdir(root)
	unlock, free := lockProject(syscall.LOCK_SH)
	if !free {
		t.Fatal("a folder that nobody uses is locked")
	}
	if code, _, stderr := runIn(t, root, "db", "reset", "--yes"); code != 1 || !strings.Contains(stderr, "null dev is running") {
		t.Errorf("reset = %d, %q; want 1 and what to stop", code, stderr)
	}
	unlock()
	if _, _, stderr := runIn(t, root, "db", "reset", "--yes"); !strings.Contains(stderr, "cannot reach the database") {
		t.Errorf("reset afterwards = %q, want it to try", stderr)
	}

	// Some file systems know no locks. That is no reason to stop.
	flock = func(int, int) error { return syscall.ENOTSUP }
	defer func() { flock = syscall.Flock }()
	if _, free := lockProject(syscall.LOCK_SH); !free {
		t.Error("without locks null dev does not start")
	}
}

func TestComposeVersion(t *testing.T) {
	t.Chdir(t.TempDir())
	for content, want := range map[string]string{
		"services:\n  postgres:\n    image: postgres:16-alpine\n":    "16",
		"services:\n  postgres:\n    image: \"postgres:17.2\"\n":     "17",
		"services:\n  postgres:\n    image: example.com/postgis:3\n": "",
	} {
		write(t, ".", "compose.yaml", content)
		if got, err := composeVersion(); err != nil || got != want {
			t.Errorf("composeVersion = %q, %v; want %q\n%s", got, err, want, content)
		}
	}
}
