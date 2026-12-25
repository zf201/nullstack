package testkit

import (
	"strings"
	"testing"
	"time"
)

func TestDropLeftoversKeepsDatabasesInUse(t *testing.T) {
	conn := admin(t)
	suffix := shortSuffix()
	left := testPrefix + "left_" + suffix
	template := templatePrefix + "left_" + suffix
	foreign := "other_" + suffix
	for _, name := range []string{left, template, foreign} {
		execute(t, conn, "CREATE DATABASE "+name)
		t.Cleanup(func() { drop(t, name) })
	}
	execute(t, conn, "CREATE ROLE "+left+" SUPERUSER")
	t.Cleanup(func() { execute(t, conn, dropUsers(left)) })
	url := EmptyDatabase(t) // belongs to this test, though nobody is connected
	used := url[strings.LastIndex(url, "/")+1:]
	used, _, _ = strings.Cut(used, "?")
	next := used + "_next" // as a restored backup
	execute(t, conn, "CREATE DATABASE "+next)
	t.Cleanup(func() { drop(t, next) })

	// More than once, because a test of "null db up" may be dropping it right now.
	for range 50 {
		if _, err := DropLeftovers(t.Context(), ServerURL()); err != nil {
			t.Fatal(err)
		}
		if !exists(t, conn, left) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for name, want := range map[string]bool{left: false, used: true, next: true, template: true, foreign: true} {
		if got := exists(t, conn, name); got != want {
			t.Errorf("%s exists = %t, want %t", name, got, want)
		}
	}
	var user bool
	if err := conn.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)", left).Scan(&user); err != nil || user {
		t.Errorf("the user of the test that was killed exists = %t, %v", user, err)
	}
}

// The error goes to the terminal of "null db up".
func TestDropLeftoversNeverShowsThePassword(t *testing.T) {
	_, err := DropLeftovers(t.Context(), "postgres://app:12/s3cret@127.0.0.1:1/app")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v, want one without the password", err)
	}
}
