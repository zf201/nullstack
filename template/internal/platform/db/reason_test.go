package db_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

func TestReasonShowsNoValue(t *testing.T) {
	change := func(f func(*url.URL)) string {
		u, err := url.Parse(testkit.ServerURL())
		if err != nil {
			t.Fatal(err)
		}
		f(u)
		return u.String()
	}
	for name, c := range map[string]struct{ address, want string }{
		"nothing answers":  {"postgres://s3cret-user:s3cret@127.0.0.1:1/s3cret-db?sslmode=disable", "nothing answers"},
		"no such host":     {"postgres://s3cret-user:s3cret@s3cret-host.invalid/s3cret-db?sslmode=disable", "host in DATABASE_URL is not known"},
		"bad address":      {"postgres://s3cret-user:12/s3cret@127.0.0.1/x", "percent-encoded"},
		"no such database": {change(func(u *url.URL) { u.Path = "/s3cret-db" }), "no database with the name"},
		"wrong user":       {change(func(u *url.URL) { u.User = url.UserPassword("s3cret-user", "s3cret") }), "refuses the user or the password"},
		"no TLS there":     {change(func(u *url.URL) { u.RawQuery = "sslmode=require" }), "sslmode"},
	} {
		pool, err := db.Open(t.Context(), c.address)
		if err == nil {
			pool.Close()
			t.Errorf("%s: it can be opened", name)
			continue
		}
		if got := db.Reason(err); !strings.Contains(got, c.want) || strings.Contains(got, "s3cret") || strings.Contains(got, "127.0.0.1") {
			t.Errorf("%s: Reason = %q, want %q and no value; the error was %v", name, got, c.want, err)
		}
	}
}

// Such as a server that is told to stop while it still starts.
func TestReasonOfACommandThatWasStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := db.Open(ctx, testkit.ServerURL()); err == nil || !db.Unreachable(err) || !strings.Contains(db.Reason(err), "was stopped") {
		t.Errorf("Reason = %q", db.Reason(err))
	}
}
