package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

// setEnv gives valid settings, so that no .env is read or made.
func setEnv(t *testing.T, name, value string) {
	t.Helper()
	for k, v := range map[string]string{
		"ENV":          "test",
		"DATABASE_URL": "postgres://app:s3cret@127.0.0.1:1/app?sslmode=disable",
		"BASE_URL":     "http://127.0.0.1:8080",
		"MAIL_FROM":    "app@example.com",
		"SMTP_URL":     "smtp://mail.example.com",
	} {
		t.Setenv(k, v)
	}
	t.Setenv(name, value)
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
	setEnv(t, "ENV", "production")
	t.Setenv("BASE_URL", "https://app.example.com")
	code, _, stderr := runIn(t, t.TempDir(), "db", "reset", "--yes")
	if code != 1 || !strings.Contains(stderr, "production") {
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
		if got := confirm(strings.NewReader(answer), &out, "Sure?"); got != want || !strings.Contains(out.String(), "Sure?") {
			t.Errorf("confirm(%q) = %t after %q, want %t", answer, got, out.String(), want)
		}
	}

	code, stdout, stderr := runIn(t, t.TempDir(), "db", "reset", "--yes")
	if code != 0 || !strings.Contains(stdout, "00001_base.sql") {
		t.Errorf("run = %d, %q, %q; want 0 and the migrations", code, stdout, stderr)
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
	write(t, root, ".env.example", "ENV=production\n")
	t.Setenv("BASE_URL", "https://app.example.com")
	_, stdout, _ := runIn(t, root, "db", "reset", "--yes")
	if got := read(t, root, ".env"); got != "ENV=production\n" || !strings.Contains(stdout, ".env.example") {
		t.Errorf(".env = %q after %q, want the example and a word about it", got, stdout)
	}

	write(t, root, ".env", "ENV=production\nMINE=1\n")
	_, stdout, _ = runIn(t, root, "db", "reset", "--yes")
	if got := read(t, root, ".env"); !strings.Contains(got, "MINE") || strings.Contains(stdout, ".env") {
		t.Errorf(".env = %q after %q, want it left alone", got, stdout)
	}
}

func TestShellGoesOnlyToTheCheckedDatabase(t *testing.T) {
	inherited := []string{
		"PATH=/bin", "PGHOSTADDR=10.0.0.5", "PGSERVICE=other", "PGSERVICEFILE=/x", "PGOPTIONS=-c x=y",
		"PGHOST=db.example.com", "PGDATABASE=othershop", "PGSSLMODE=require", "PSQL_PAGER=less",
	}
	local := db.Local{Host: "127.0.0.1", Port: "5432", User: "ana", Password: "s3cret", Name: "shop", SSLMode: "disable"}
	got := shellEnvironment(inherited, local)
	slices.Sort(got)
	want := []string{
		"PATH=/bin", "PGDATABASE=shop", "PGHOST=127.0.0.1", "PGPASSWORD=s3cret", "PGPORT=5432",
		"PGSSLMODE=disable", "PGUSER=ana", "PSQL_PAGER=less",
	}
	if !slices.Equal(got, want) {
		t.Errorf("environment = %q, want %q", got, want)
	}

	local.SSLMode, local.Password = "", ""
	for _, entry := range shellEnvironment(inherited, local) {
		if strings.HasPrefix(entry, "PGSSLMODE") || strings.HasPrefix(entry, "PGPASSWORD") {
			t.Errorf("environment has %q, want nothing for what is not set", entry)
		}
	}
}
