package db_test

import (
	"strings"
	"testing"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestParseLocal(t *testing.T) {
	want := db.Local{Host: "127.0.0.1", Port: "55432", User: "ana", Password: "s3cret", Name: "shop"}
	got, err := db.ParseLocal("postgres://ana:s3cret@127.0.0.1:55432/shop?sslmode=disable")
	if err != nil || got != want {
		t.Errorf("ParseLocal = %+v, %v; want %+v", got, err, want)
	}
	for _, url := range []string{"postgres://app@localhost/app", "postgres://app@[::1]:5432/app"} {
		if _, err := db.ParseLocal(url); err != nil {
			t.Errorf("ParseLocal(%s) = %v, want it accepted", url, err)
		}
	}
}

func TestParseLocalRefusesOtherHosts(t *testing.T) {
	t.Setenv("PGHOST", "db.example.com") // counts when the address has no host
	for _, url := range []string{
		"postgres://app:s3cret@db.example.com/app",
		"postgres://app:s3cret@127.0.0.1/app?host=db.example.com",
		"postgres://app:s3cret@127.0.0.1,db.example.com/app",
		"postgres://app:s3cret@localhost.example.com/app",
		"postgres://app:s3cret@10.0.0.5/app",
		"postgres:///app",
		"host=db.example.com dbname=app",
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

func TestRecreate(t *testing.T) {
	url := testkit.EmptyDatabase(t)
	pool, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close() // still connected while the database is recreated
	if _, err := pool.Exec(t.Context(), "CREATE TABLE notes (body text)"); err != nil {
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
	if err := again.QueryRow(t.Context(), "SELECT to_regclass('notes') IS NULL").Scan(&gone); err != nil || !gone {
		t.Errorf("the table is gone = %t, %v; want an empty database", gone, err)
	}
}
