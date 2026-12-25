package main

import (
	"strings"
	"testing"
)

// The stand-in answers as the app does.
const fakeJobs = `package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	fmt.Println(strings.Join(os.Args[1:], " "))
	if len(os.Args) == 4 && os.Args[3] == "gone" {
		fmt.Fprintln(os.Stderr, "there is no job gone")
		os.Exit(1)
	}
}
`

func TestJobRunPassesOn(t *testing.T) {
	root := t.TempDir()
	write(t, root, "go.mod", "module x\n\ngo 1.27\n")
	write(t, root, "cmd/app/main.go", fakeJobs)
	setEnv(t, "ENV", "test")
	for _, c := range []struct {
		args []string
		code int
		want string
		errs string
	}{
		{[]string{"job", "run", "customers.created"}, 0, "job run customers.created\n", ""},
		{[]string{"job", "run"}, 0, "job run\n", ""},
		{[]string{"job", "run", "gone"}, 1, "job run gone\n", "there is no job gone\n"},
	} {
		if code, stdout, stderr := runIn(t, root, c.args...); code != c.code || stdout != c.want || stderr != c.errs {
			t.Errorf("run(%q) = %d, %q, %q; want %d, %q and %q", c.args, code, stdout, stderr, c.code, c.want, c.errs)
		}
	}
	if code, _, stderr := runIn(t, root, "job", "run", "a", "b"); code != 2 || !strings.Contains(stderr, `"b"`) {
		t.Errorf("two kinds = %d, %q; want 2 and the one too many", code, stderr)
	}
	if code, _, stderr := runIn(t, root, "job"); code != 2 || !strings.Contains(stderr, "job run") || strings.Contains(stderr, "db up") {
		t.Errorf("run(job) = %d, %q; want 2 and the job commands", code, stderr)
	}
	t.Setenv("DATABASE_URL", "postgres://app:s3cret@db.example.com:5432/shop")
	if code, stdout, stderr := runIn(t, root, "job", "run", "x"); code != 1 || stdout != "" || !strings.Contains(stderr, "only works on a local database") {
		t.Errorf("elsewhere = %d, %q, %q; want a refusal", code, stdout, stderr)
	}
}

func TestJobGetsTimeToStop(t *testing.T) {
	if got := jobCommand(t.Context(), "app", nil).WaitDelay; got != stopGrace {
		t.Errorf("a stopped job is killed after %v, want %v as with null dev", got, stopGrace)
	}
}
