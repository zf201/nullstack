package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// "version" and "update" are about null itself, so a project's commands of the
// same name are out of its way. fakeDev answers anything with its own code.
func TestVersion(t *testing.T) {
	want := "null dev (" + runtime.Version() + ")\n"
	for _, dir := range []string{t.TempDir(), newProject(t, fakeDev)} {
		for _, arg := range []string{"version", "--version"} {
			if code, stdout, stderr := finish(t, null(t, dir, arg)); code != 0 || stdout != want || stderr != "" {
				t.Errorf("null %s = %d, %q, %q; want %q", arg, code, stdout, stderr, want)
			}
		}
	}
}

// The test binary is a local build, so this needs neither Go nor the network.
func TestUpdateOfALocalBuild(t *testing.T) {
	for _, dir := range []string{t.TempDir(), newProject(t, fakeDev)} {
		cmd := null(t, dir, "update")
		cmd.Env = append(cmd.Env, "PATH="+t.TempDir())
		if code, stdout, stderr := finish(t, cmd); code != 0 || !strings.Contains(stdout, "local build") || stderr != "" {
			t.Errorf("null update = %d, %q, %q", code, stdout, stderr)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{
		{"update", "--force"}, {"update", "v0.1.0"}, {"update", "--check", "x"},
		{"version", "--short"}, {"--version", "x"},
	} {
		code, stdout, stderr := finish(t, null(t, t.TempDir(), args...))
		if code != 2 || !strings.HasPrefix(stderr, "usage: null ") || strings.Count(stderr, "\n") != 1 || stdout != "" {
			t.Errorf("null %v = %d, %q, %q; want 2 and a usage line", args, code, stdout, stderr)
		}
	}
}

func TestCheckForUpdates(t *testing.T) {
	cmd := null(t, t.TempDir(), "update", "--check")
	cmd.Env = append(cmd.Env, fakeGo(t, "echo github.com/zf201/nullstack/cli v0.1.0\n"))
	if code, stdout, stderr := finish(t, cmd); code != 0 || !strings.Contains(stdout, "v0.1.0") || stderr != "" {
		t.Errorf("null update --check = %d, %q, %q", code, stdout, stderr)
	}
}

func TestCheckWithoutNetwork(t *testing.T) {
	cmd := null(t, t.TempDir(), "update", "--check")
	cmd.Env = append(cmd.Env, fakeGo(t, "echo 'dial tcp: no route to host' >&2\nexit 1\n"))
	code, stdout, stderr := finish(t, cmd)
	if code != 1 || !strings.Contains(stderr, "no route to host") || !strings.Contains(stderr, "network") || stdout != "" {
		t.Errorf("null update --check = %d, %q, %q; want 1, Go's message and a hint", code, stdout, stderr)
	}
}

func TestCheckWithoutGo(t *testing.T) {
	for dir, want := range map[string]string{
		t.TempDir():            "null update needs Go,",
		newProject(t, fakeDev): "this project needs Go 1.26.0,",
	} {
		cmd := null(t, dir, "update", "--check")
		cmd.Env = append(cmd.Env, "PATH="+t.TempDir())
		code, _, stderr := finish(t, cmd)
		if code != 1 || !strings.Contains(stderr, want) || !strings.Contains(stderr, "https://go.dev/dl") {
			t.Errorf("null update --check = %d, %q; want 1 and %q", code, stderr, want)
		}
	}
}

// Ctrl+C stops Go, and leaves nothing behind.
func TestStoppedWhileUpdating(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	path := fakeGo(t, "touch "+ready+"\nexec sleep 60\n")
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		os.Remove(ready)
		tmp := t.TempDir()
		cmd := null(t, t.TempDir(), "update", "--check")
		cmd.Env = append(cmd.Env, path, "TMPDIR="+tmp)
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		for limit := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(limit) {
				t.Fatal("go was not called")
			}
		}
		begin := time.Now()
		cmd.Process.Signal(s) // to null alone: it has to stop Go itself
		cmd.Wait()
		if code := cmd.ProcessState.ExitCode(); code != 128+int(s) || out.Len() != 0 || time.Since(begin) > 30*time.Second {
			t.Errorf("null ended with %d after %s, saying %q; want %d at once and nothing", code, time.Since(begin), out.String(), 128+int(s))
		}
		if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}

// A signal that comes once the update is done does not take back its result.
func TestSignalAfterTheUpdate(t *testing.T) {
	for script, want := range map[string]int{
		"echo github.com/zf201/nullstack/cli v0.1.0\n": 0,
		"exit 1\n": 128 + int(syscall.SIGTERM),
	} {
		for range 5 {
			cmd := null(t, t.TempDir(), "update", "--check")
			cmd.Env = append(cmd.Env, fakeGo(t, script), "SIGNAL_AFTER_UPDATE=1")
			if code, stdout, stderr := finish(t, cmd); code != want {
				t.Fatalf("null = %d, %q, %q; want %d", code, stdout, stderr, want)
			}
		}
	}
}
