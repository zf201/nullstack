package db_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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

// The user of a restored database may drop it, but not make it again.
func TestUserWhoMayNotCreateDatabases(t *testing.T) {
	address := testkit.DatabaseOfOwnUser(t)
	local, err := db.ParseLocal(address)
	if err != nil {
		t.Fatal(err)
	}
	name := local.Name + "_limited"
	limited, err := db.CreateLimited(t.Context(), address, name)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Drop(context.Background(), address, name)
	err = db.Recreate(t.Context(), limited)
	_, second := db.CreateLimited(t.Context(), limited, name+"2")
	for what, err := range map[string]error{"Recreate": err, "CreateLimited": second} {
		if err == nil || !strings.Contains(err.Error(), "may not create databases") || !strings.Contains(err.Error(), "change it back") {
			t.Errorf("%s = %v, want what to do", what, err)
		}
	}
	pool, err := db.Open(t.Context(), limited)
	if err != nil {
		t.Fatalf("the database is gone: %v", err)
	}
	pool.Close()
}

func TestCreateLimited(t *testing.T) {
	address := testkit.DatabaseOfOwnUser(t)
	local, err := db.ParseLocal(address)
	if err != nil {
		t.Fatal(err)
	}
	name := local.Name + "_limited"
	limited, err := db.CreateLimited(t.Context(), address+"&dbname="+local.Name+"&user="+local.User, name)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(t.Context(), limited)
	if err != nil {
		t.Fatal(err)
	}
	var is bool
	var in string
	err = pool.QueryRow(t.Context(), "SELECT rolsuper OR rolcreaterole OR rolcreatedb, current_database() FROM pg_roles WHERE rolname = session_user").Scan(&is, &in)
	if err != nil || is || in != name {
		t.Errorf("in %s, may do more than its owner = %t, %v; want %s and no more", in, is, err, name)
	}
	pool.Close()

	if _, err := db.CreateLimited(t.Context(), address, name); err == nil {
		t.Error("a database that is there was taken for a new one")
	}
	for range 2 { // the second time there is none
		if err := db.Drop(t.Context(), address, name); err != nil {
			t.Error(err)
		}
	}
	if _, err := db.Open(t.Context(), limited); err == nil {
		t.Error("the database is still there")
	}

	// What was restored can change the user that it runs as, and for all databases.
	conn, err := pgx.Connect(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	user := local.User + "_restored"
	for _, sql := range []string{
		"ALTER ROLE " + user + " PASSWORD 'theirs'", "ALTER ROLE " + user + " SET default_transaction_read_only = on",
		"ALTER ROLE " + user + " IN DATABASE " + local.Name + " SET search_path = nowhere",
	} {
		if _, err := conn.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	// Two at once, as two restores.
	made := make(chan error, 2)
	for _, name := range []string{name, name + "2"} {
		go func() {
			limited, err := db.CreateLimited(t.Context(), address, name)
			if err == nil {
				var pool *pgxpool.Pool
				if pool, err = db.Open(t.Context(), limited); err == nil {
					_, err = pool.Exec(t.Context(), "CREATE TABLE test_notes (body text)")
					pool.Close()
				}
			}
			made <- errors.Join(err, db.Drop(context.Background(), address, name))
		}()
	}
	for range 2 {
		if err := <-made; err != nil {
			t.Errorf("after the user was changed: %v", err)
		}
	}
	var settings int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM pg_db_role_setting WHERE setrole = $1::regrole", user).Scan(&settings); err != nil || settings != 0 {
		t.Errorf("the user has %d settings left, %v", settings, err)
	}

	if _, err := conn.Exec(t.Context(), "ALTER ROLE "+user+" SUPERUSER"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateLimited(t.Context(), address, name); err == nil || !strings.Contains(err.Error(), user+" is a superuser") {
		t.Errorf("with a superuser = %v, want a refusal", err)
	}
	const remote = "postgres://ana:s3cret@db.example.com:5432/shop"
	if _, err := db.CreateLimited(t.Context(), remote, "x"); err == nil || !strings.Contains(err.Error(), "only works on a local database") {
		t.Errorf("CreateLimited on another computer = %v, want a refusal", err)
	}
	if err := db.Drop(t.Context(), remote, "x"); err == nil || !strings.Contains(err.Error(), "only works on a local database") {
		t.Errorf("Drop on another computer = %v, want a refusal", err)
	}
}
