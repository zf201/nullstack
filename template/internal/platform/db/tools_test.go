package db_test

import (
	"encoding/pem"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"example.com/app/internal/platform/db"
)

func TestToolsGoOnlyToTheDatabaseOfTheAddress(t *testing.T) {
	inherited := []string{
		"PATH=/bin", "PGHOSTADDR=10.0.0.5", "PGSERVICE=other", "PGSERVICEFILE=/x", "PGOPTIONS=-c x=y",
		"PGDATABASE=othershop", "PGSSLMODE=require", "PGSSLROOTCERT=/ca.pem", "PSQL_PAGER=less",
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	ca := filepath.Join(t.TempDir(), "my ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string][]string{
		"postgres://ana:s3%2Fcret@127.0.0.1:5432/shop?sslmode=disable&pool_max_conns=3": {
			"PGHOST=127.0.0.1", "PGPASSWORD=s3/cret", "PGPORT=5432", "PGSSLMODE=disable", "PGSSLROOTCERT=/ca.pem"},
		"postgres://ana@db.example.com/shop?sslmode=verify-full&sslrootcert=" + url.PathEscape(ca): {
			"PGHOST=db.example.com", "PGPORT=5432", "PGSSLMODE=verify-full", "PGSSLROOTCERT=" + ca},
		"postgres://ana@a.example.com:1,b.example.com:2/shop?sslmode=prefer": {
			"PGHOST=a.example.com,b.example.com", "PGPORT=1,2", "PGSSLMODE=prefer", "PGSSLROOTCERT=/ca.pem"},
		"postgres://ana@/shop?host=/run/postgresql&sslmode=disable": {
			"PGHOST=/run/postgresql", "PGPORT=5432", "PGSSLMODE=disable", "PGSSLROOTCERT=/ca.pem"},
	} {
		got, err := db.ToolEnvironment(inherited, address)
		slices.Sort(got)
		want = append(want, "PATH=/bin", "PGCONNECT_TIMEOUT=10", "PGDATABASE=shop", "PGUSER=ana", "PSQL_PAGER=less")
		slices.Sort(want)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q, %v\nwant %q", address, got, err, want)
		}
	}
	if _, err := db.ToolEnvironment(nil, "postgres://ana:12/s3cret@h/shop"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("a wrong address: %v, want an error without the password", err)
	}
}

func TestNamed(t *testing.T) {
	for address, want := range map[string]string{
		"postgres://ana:s3%2Fcret@127.0.0.1:5432/shop":                                       "postgres://ana:s3%2Fcret@127.0.0.1:5432/other",
		"postgres://ana@127.0.0.1:5432/?dbname=shop&sslmode=disable&sslrootcert=/my%20+.pem": "postgres://ana@127.0.0.1:5432/other?sslmode=disable&sslrootcert=/my%20+.pem",
	} {
		if got, err := db.Named(address, "other"); err != nil || got != want {
			t.Errorf("Named(%s) = %s, %v; want %s", address, got, err, want)
		}
	}
}

func TestMajor(t *testing.T) {
	for version, want := range map[string]int{"13.23": 13, "19beta1": 19, "9.6.1": 9, "": 0, "devel": 0} {
		if got := db.Major(version); got != want {
			t.Errorf("Major(%q) = %d, want %d", version, got, want)
		}
	}
}
