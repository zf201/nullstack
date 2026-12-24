package testkit

import (
	"slices"
	"strings"
	"testing"
)

func TestDropLeftoversKeepsDatabasesInUse(t *testing.T) {
	conn := admin(t)
	suffix := strings.TrimPrefix(testName(), testPrefix)
	left := testPrefix + "left_" + suffix
	template := templatePrefix + "left_" + suffix
	foreign := "other_" + suffix
	for _, name := range []string{left, template, foreign} {
		execute(t, conn, "CREATE DATABASE "+name)
		t.Cleanup(func() { drop(t, name) })
	}
	url := EmptyDatabase(t) // belongs to this test, though nobody is connected
	used := url[strings.LastIndex(url, "/")+1:]
	used, _, _ = strings.Cut(used, "?")

	dropped, err := DropLeftovers(t.Context(), ServerURL())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(dropped, left) {
		t.Errorf("dropped = %q, want %s among them", dropped, left)
	}
	for name, want := range map[string]bool{left: false, used: true, template: true, foreign: true} {
		if got := exists(t, conn, name); got != want {
			t.Errorf("%s exists = %t, want %t", name, got, want)
		}
	}
}

// The error goes to the terminal of "null db up".
func TestDropLeftoversNeverShowsThePassword(t *testing.T) {
	_, err := DropLeftovers(t.Context(), "postgres://app:12/s3cret@127.0.0.1:1/app")
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v, want one without the password", err)
	}
}
