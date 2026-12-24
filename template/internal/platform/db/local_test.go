package db_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestParseLocal(t *testing.T) {
	want := db.Local{Host: "127.0.0.1", Port: "5432", User: "ana", Password: "s3cret", Name: "shop", SSLMode: "disable"}
	got, err := db.ParseLocal("postgres://ana:s3cret@127.0.0.1:5432/shop?sslmode=disable")
	if err != nil || got != want {
		t.Errorf("ParseLocal = %+v, %v; want %+v", got, err, want)
	}
	for _, url := range []string{"postgres://app@localhost:5432/app", "postgres://app@[::1]:5432/app", "postgresql://app@LocalHost/app?port=5432"} {
		if _, err := db.ParseLocal(url); err != nil {
			t.Errorf("ParseLocal(%s) = %v, want it accepted", url, err)
		}
	}
}

func TestParseLocalRefusesOtherHosts(t *testing.T) {
	for _, url := range []string{
		"postgres://app:s3cret@db.example.com/shop",
		"postgres://app:s3cret@127.0.0.1/app?host=db.example.com",
		"postgres://app:s3cret@127.0.0.1,db.example.com/shop",
		"postgres://app:s3cret@localhost.example.com/shop",
		"postgres://app:s3cret@10.0.0.5/app",
	} {
		_, err := db.ParseLocal(url)
		if err == nil || !strings.Contains(err.Error(), "only works on a local database") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("ParseLocal(%s) = %v, want a refusal without the password", url, err)
		}
		if err := db.Recreate(t.Context(), url); err == nil || !strings.Contains(err.Error(), "only works on a local database") {
			t.Errorf("Recreate(%s) = %v, want a refusal", url, err)
		}
	}
}

// Such an address is split in the wrong place, so what would be named as the
// host or the database is a part of the password.
func TestParseLocalRefusesAMissplitAddress(t *testing.T) {
	for _, url := range []string{
		"postgres://app:12/s3cret@127.0.0.1:1/app",
		"postgres://app:s3@cret@127.0.0.1:1/app",
		"postgres://app:x@localhost,s3cret@127.0.0.1:1/app",
		"postgres://127.0.0.1:1/app?password=s3cret",
	} {
		_, err := db.ParseLocal(url)
		if err == nil || !strings.Contains(err.Error(), "percent-encoded") || strings.Contains(err.Error(), "s3") {
			t.Errorf("ParseLocal(%s) = %v, want a refusal without the password", url, err)
		}
		if err := db.Recreate(t.Context(), url); err == nil || strings.Contains(err.Error(), "s3") {
			t.Errorf("Recreate(%s) = %v, want a refusal without the password", url, err)
		}
	}
}

// pgx fills what an address leaves out from the environment and service files.
// Every address here leads to port 1, where nothing listens: if the refusal were
// missing, no database could be harmed.
func TestParseLocalNeedsACompleteAddress(t *testing.T) {
	services := filepath.Join(t.TempDir(), "services")
	if err := os.WriteFile(services, []byte("[other]\nhost=127.0.0.1\nport=1\ndbname=othershop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"PGHOST": "127.0.0.1", "PGPORT": "1", "PGDATABASE": "othershop", "PGSERVICE": "other", "PGSERVICEFILE": services,
	} {
		t.Setenv(name, value)
	}
	for _, url := range []string{
		"postgres://app:s3cret@127.0.0.1:1",
		"postgres://app:s3cret@127.0.0.1:1/",
		"postgres://app:s3cret@127.0.0.1:1/?dbname=",
		"postgres://app:s3cret@127.0.0.1:1/app?dbname=",
		"postgres://app:s3cret@127.0.0.1:1/app?host=",
		"postgres:///app?port=1",
		"postgres://app:s3cret@:1/app",
		"postgres:///app?service=other&port=1",
		"host=127.0.0.1 port=1 password=s3cret",
		"postgres://app:s3cret@127.0.0.1/app",
		"postgres://app:s3cret@127.0.0.1:/app",
		"postgres://app:s3cret@127.0.0.1:1/app?port=",
	} {
		_, err := db.ParseLocal(url)
		if err == nil || !strings.Contains(err.Error(), "must name the host, the port and the database") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("ParseLocal(%s) = %v, want a refusal without the password", url, err)
		}
		if err := db.Recreate(t.Context(), url); err == nil || !strings.Contains(err.Error(), "must name the host, the port and the database") {
			t.Errorf("Recreate(%s) = %v, want a refusal", url, err)
		}
	}
	got, err := db.ParseLocal("postgres://app@127.0.0.1:1/shop")
	if err != nil || got.Host != "127.0.0.1" || got.Name != "shop" {
		t.Errorf("ParseLocal = %+v, %v; want what the address says", got, err)
	}
}

func TestParseLocalBlamesTheEnvironment(t *testing.T) {
	t.Setenv("PGSERVICE", "missing")
	t.Setenv("PGSERVICEFILE", "/nowhere")
	if _, err := db.ParseLocal("postgres://app:s3cret@127.0.0.1:1/app"); err == nil || !strings.Contains(err.Error(), "PGSERVICE") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v, want the environment named as a cause, and no password", err)
	}
}

func TestParseLocalSSLMode(t *testing.T) {
	t.Setenv("PGSSLMODE", "require")
	for url, want := range map[string]string{
		"postgres://app@localhost:1/app":                 "require",
		"postgres://app@localhost:1/app?sslmode=disable": "disable",
	} {
		if got, err := db.ParseLocal(url); err != nil || got.SSLMode != want {
			t.Errorf("ParseLocal(%s) has SSL mode %q, %v; want %q", url, got.SSLMode, err, want)
		}
	}
}

func TestDescribe(t *testing.T) {
	for address, want := range map[string]string{
		"postgres://app:s3cret@127.0.0.1:5432/shop":                         "shop on 127.0.0.1:5432",
		"postgres://app:s3cret@[::1]:5432/shop":                             "shop on [::1]:5432",
		"postgres://app:s3cret@127.0.0.1:1/shop?host=db.example.com&port=2": "shop on db.example.com:2",
		"postgres://app:s3cret@127.0.0.1:1,db.example.com:2/shop":           "shop on 127.0.0.1:1, db.example.com:2",
		"postgres://app:s3cret/x@127.0.0.1:1/shop":                          db.Unreadable,
		"host=127.0.0.1 password=s3cret":                                    db.Unreadable,
		"":                                                                  db.Unreadable,
	} {
		if got := db.Describe(address); got != want {
			t.Errorf("Describe(%s) = %q, want %q", address, got, want)
		}
	}
}

func TestRecreate(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close() // still connected while the database is recreated
	if _, err := pool.Exec(t.Context(), "CREATE TABLE test_notes (body text)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Recreate(t.Context(), url); err != nil {
		t.Fatal(err)
	}

	again, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	var gone bool
	if err := again.QueryRow(t.Context(), "SELECT to_regclass('test_notes') IS NULL").Scan(&gone); err != nil || !gone {
		t.Errorf("the table is gone = %t, %v; want an empty database", gone, err)
	}
}
