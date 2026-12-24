package main

import (
	"os"
	"slices"
	"strings"
	"testing"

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
	setEnv(t, "DATABASE_URL", "postgres://app:s3cret@db.example.com/app")
	for _, args := range [][]string{{"db", "reset", "--yes"}, {"db", "up"}, {"db", "migrate"}, {"db", "shell"}} {
		code, _, stderr := runIn(t, t.TempDir(), args...)
		if code != 1 || !strings.Contains(stderr, "only works on a local database") || strings.Contains(stderr, "s3cret") {
			t.Errorf("run(%q) = %d, %q; want 1 and a refusal without the password", args, code, stderr)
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
	local := db.Local{Host: "127.0.0.1", Port: "55432", User: "ana", Password: "s3cret", Name: "shop", SSLMode: "disable"}
	got := shellEnvironment(inherited, local)
	slices.Sort(got)
	want := []string{
		"PATH=/bin", "PGDATABASE=shop", "PGHOST=127.0.0.1", "PGPASSWORD=s3cret", "PGPORT=55432",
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
