package main

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// runIn runs a command as in the project's folder root, without a terminal.
func runIn(t *testing.T, root string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Chdir(root)
	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	var out, errOut bytes.Buffer
	code = run(t.Context(), args, stdin, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestUnknownCommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"chek"}, "did you mean null check?"},
		{[]string{"db", "rest"}, "did you mean null db reset?"},
		{[]string{"something"}, "null help"},
	} {
		code, stdout, stderr := runIn(t, t.TempDir(), c.args...)
		if code != 2 || !strings.Contains(stderr, c.want) || stdout != "" {
			t.Errorf("run(%q) = %d, %q, %q; want 2 and %q", c.args, code, stdout, stderr, c.want)
		}
	}
	if _, _, stderr := runIn(t, t.TempDir(), "something"); strings.Contains(stderr, "did you mean") {
		t.Errorf("message = %q, want no guess for a word that is like no command", stderr)
	}
}

func TestUnknownFlag(t *testing.T) {
	for _, args := range [][]string{{"check", "--fsat"}, {"gen", "extra"}, {"db", "reset", "--force"}} {
		code, _, stderr := runIn(t, t.TempDir(), args...)
		if code != 2 || !strings.Contains(stderr, args[len(args)-1]) {
			t.Errorf("run(%q) = %d, %q; want 2 and the unknown argument", args, code, stderr)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"-h"}} {
		code, stdout, stderr := runIn(t, t.TempDir(), args...)
		if code != 0 || stderr != "" {
			t.Errorf("run(%q) = %d, %q; want 0", args, code, stderr)
		}
		for _, c := range commands {
			if !strings.Contains(stdout, "  "+c.name+" ") || !strings.Contains(stdout, c.summary) {
				t.Errorf("run(%q) does not list %s", args, c.name)
			}
		}
		if strings.Contains(stdout, "\x1b") {
			t.Errorf("run(%q) uses colour without a terminal", args)
		}
	}
	for _, args := range [][]string{{"db", "reset", "--help"}, {"db", "reset", "--yes", "-h"}, {"help", "db", "reset"}} {
		code, stdout, _ := runIn(t, t.TempDir(), args...)
		if code != 0 || !strings.Contains(stdout, "null db reset --yes") || strings.Contains(stdout, "null check") {
			t.Errorf("run(%q) = %d, %q; want the help of db reset only", args, code, stdout)
		}
	}
	if code, _, stderr := runIn(t, t.TempDir(), "db"); code != 2 || !strings.Contains(stderr, "db migrate") {
		t.Errorf("run(db) = %d, %q; want 2 and the db commands", code, stderr)
	}
}

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "web", "src")
	for _, dir := range []string{sub, filepath.Join(root, "cmd", "dev")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := findRoot(sub); err == nil {
		t.Error("found a project where there is none")
	}
	write(t, root, "go.mod", "module x\n")
	write(t, root, "cmd/dev/main.go", "package main\n")
	write(t, root, "web/go.mod", "module other\n") // not a project by itself
	if got, err := findRoot(sub); err != nil || got != root {
		t.Errorf("findRoot = %q, %v; want %q", got, err, root)
	}
}

// write makes a file, and the folders it needs.
func write(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// TestMain also stands in for a command that runs until it is stopped.
func TestMain(m *testing.M) {
	if pidFile := os.Getenv("RUN_UNTIL_STOPPED"); pidFile != "" {
		lookForParent = 50 * time.Millisecond
		ctx, stop := untilStopped()
		defer stop()
		os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		<-ctx.Done()
		return
	}
	// The tests must not depend on where they run. Those about CI set it, and
	// those about nohup start it.
	os.Unsetenv("CI")
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP) // or children inherit that nohup ignores it
	var err error
	if scripts, err = os.MkdirTemp("", "dev-test-"); err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", scripts) // for all that the commands leave there
	code := m.Run()
	os.RemoveAll(scripts)
	os.Exit(code)
}

// "go run" does not pass on the signal that kills it.
func TestStopsWhenItsParentIsKilled(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	parent := exec.Command("sh", "-c", `"$0"; true`, os.Args[0])
	parent.Env = append(os.Environ(), "RUN_UNTIL_STOPPED="+pidFile)
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	pid := waitForPID(t, pidFile)
	parent.Process.Kill()
	parent.Wait()
	waitUntilGone(t, pid)
}

// nohup asks for a command that goes on when its shell has ended.
func TestGoesOnWithoutItsParentUnderNohup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	parent := exec.Command("sh", "-c", `trap "" HUP; "$0"; true`, os.Args[0])
	parent.Env = append(os.Environ(), "RUN_UNTIL_STOPPED="+pidFile)
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	pid := waitForPID(t, pidFile)
	defer func() {
		syscall.Kill(pid, syscall.SIGTERM)
		waitUntilGone(t, pid)
	}()
	parent.Process.Kill()
	parent.Wait()
	// Without nohup, it sees ten times sooner that the parent is gone.
	time.Sleep(10 * 50 * time.Millisecond)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("it ended with its parent: %v", err)
	}
}
