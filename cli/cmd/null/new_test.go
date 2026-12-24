package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// templateFolder is the real template.
func templateFolder(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../template")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// tools makes programs that only run a line of shell, and hides all others.
func tools(t *testing.T, scripts map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for name, script := range scripts {
		write(t, bin, name, "#!/bin/sh\n"+script+"\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, e := range entries {
		found = append(found, e.Name())
	}
	return strings.Join(found, " ")
}

func TestNewSaysWhatToDoNext(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	write(t, os.Getenv("HOME"), "ana.gitconfig", "[user]\n\tname = Ana\n\temail = ana@example.com\n")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(os.Getenv("HOME"), "ana.gitconfig"))
	tools(t, map[string]string{
		"git": "exec '" + git + `' "$@"`, "go": "echo go1.99.0; echo local", "node": "echo v99.0.0", "docker": "echo 2.30.0",
		"npm": `echo "$@" > called; /bin/mkdir -p node_modules/.bin; echo "added 336 packages in 3s"`,
	})
	parent := t.TempDir()
	code, stdout, stderr := finish(t, null(t, parent, "new", "shop", "--from", templateFolder(t), "--module=github.com/ana/shop"))
	want := regexp.MustCompile(`^✓ Template         nullstack ([0-9a-f]{12}(\+changes)?|unknown)
✓ Names            app Shop, Go module github.com/ana/shop
✓ Database         its own, on port \d+, password in .env
✓ Git              first commit [0-9a-f]{7,}
✓ Web packages     336 installed +\d+\.\d s

Shop is ready.

  cd shop
  null dev   start it; Docker has to be running
$`)
	if code != 0 || !want.MatchString(stdout) || stderr != "" {
		t.Errorf("null new = %d, %q, %q; want 0 and the next steps", code, stdout, stderr)
	}
	if got, err := os.ReadFile(filepath.Join(parent, "shop", "web", "called")); err != nil || !strings.HasPrefix(string(got), "ci --no-audit --no-fund --include=dev") {
		t.Errorf("npm was called with %q, %v; want ci in the folder web", got, err)
	}
	if got := names(t, parent); got != "shop" {
		t.Errorf("the folder holds %q, want only the project", got)
	}
	if mod, err := os.ReadFile(filepath.Join(parent, "shop", "go.mod")); err != nil || !strings.HasPrefix(string(mod), "module github.com/ana/shop\n") {
		t.Errorf("go.mod = %q, %v; want the module path", mod, err)
	}

	code, _, stderr = finish(t, null(t, parent, "new", "shop", "--from", templateFolder(t)))
	if code != 1 || !strings.Contains(stderr, "exists already") {
		t.Errorf("a second null new = %d, %q; want a refusal", code, stderr)
	}
}

func TestNewSaysWhatIsMissing(t *testing.T) {
	tools(t, nil)
	parent := t.TempDir()
	code, stdout, _ := finish(t, null(t, parent, "new", "shop", "--from", templateFolder(t)))
	for _, want := range []string{"Shop is ready", "git is not installed", "Go ", "npm is missing", "Node.js is missing", "Docker is missing", "\n  npm ci --prefix web\n  null dev"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("null new says %q, want %q in it", stdout, want)
		}
	}
	if code != 0 || names(t, parent) != "shop" {
		t.Errorf("null new = %d and made %q, want 0 and the project", code, names(t, parent))
	}
}

// The project is complete without its packages, so this is no failure.
func TestNewWithoutPackages(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		args   []string
		want   string
	}{
		"no network":    {"echo 'npm error network ENOTFOUND' >&2; echo 'npm error     at emit (x.js)' >&2; exit 1", nil, "✗ Web packages     not installed, npm says:\n                   npm error network ENOTFOUND\n"},
		"nothing done":  {"echo 'would add 336 packages'", nil, "✗ Web packages     not installed, npm says:\n                   would add 336 packages\n"},
		"silent server": {"exec /bin/sleep 30", nil, "✗ Web packages     not installed, gave up after 1s\n"},
		"on request":    {"echo called; exit 1", []string{"--no-install"}, "– Web packages     not installed\n"},
	} {
		tools(t, map[string]string{"npm": c.script})
		if name == "silent server" {
			t.Setenv("NPM_LIMIT", "1s")
		}
		parent := t.TempDir()
		code, stdout, stderr := finish(t, null(t, parent, append([]string{"new", "shop", "--from", templateFolder(t)}, c.args...)...))
		if code != 0 || !strings.Contains(stdout, c.want) || !strings.Contains(stdout, "\n  npm ci --prefix web\n") || strings.Contains(stdout, "called") || strings.Contains(stdout, "emit") || stderr != "" {
			t.Errorf("%s: null new = %d, %q, %q; want 0 and %q", name, code, stdout, stderr, c.want)
		}
	}
}

func TestNewStopsWithoutATrace(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		begun := filepath.Join(t.TempDir(), "begun")
		tools(t, map[string]string{"git": `case "$*" in *init*) echo > '` + begun + `'; exec /bin/sleep 30;; esac; exit 1`})
		parent := t.TempDir()
		cmd := null(t, parent, "new", "shop", "--from", templateFolder(t))
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for begin := time.Now(); ; time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(begun); err == nil {
				break
			}
			if time.Since(begin) > 20*time.Second {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				t.Fatalf("null new never came to git: %s", stderr.String())
			}
		}
		if names(t, parent) == "" {
			t.Error("nothing was written yet, so this proves nothing")
		}
		cmd.Process.Signal(signal) // to null alone, as kill does
		cmd.Wait()
		if got := cmd.ProcessState.ExitCode(); got != 130 || !strings.Contains(stderr.String(), "nothing was made") {
			t.Errorf("after %v null new = %d, %q; want 130", signal, got, stderr.String())
		}
		if got := names(t, parent); got != "" {
			t.Errorf("after %v the folder holds %q, want nothing", signal, got)
		}
	}
}

// The tests are a local build too.
func TestNewNeedsASourceInALocalBuild(t *testing.T) {
	parent := t.TempDir()
	code, _, stderr := finish(t, null(t, parent, "new", "shop"))
	if code != 1 || !strings.Contains(stderr, "--from") || names(t, parent) != "" {
		t.Errorf("null new = %d, %q; want 1 and the flag to use", code, stderr)
	}
}

func TestNewRefusesWrongCalls(t *testing.T) {
	parent := t.TempDir()
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "null new --help"},
		{[]string{"shop", "cart"}, 2, "one name"},
		{[]string{"shop", "--form", "x"}, 2, "null new --help"},
		{[]string{"My App"}, 1, "lower-case"},
		{[]string{"shop", "--module", "a b"}, 1, "module"},
		{[]string{"shop", "--from", parent}, 1, "template"},
	} {
		code, stdout, stderr := finish(t, null(t, parent, append([]string{"new"}, c.args...)...))
		if code != c.code || !strings.Contains(stderr, c.want) || stdout != "" {
			t.Errorf("null new %q = %d, %q, %q; want %d and %q", c.args, code, stdout, stderr, c.code, c.want)
		}
	}
	if got := names(t, parent); got != "" {
		t.Errorf("the folder holds %q, want nothing", got)
	}
	code, stdout, _ := finish(t, null(t, parent, "new", "--help"))
	if code != 0 || !strings.Contains(stdout, "--module") {
		t.Errorf("null new --help = %d, %q; want the help", code, stdout)
	}
}
