package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain also stands in for the null command, so that the tests can run it
// as a process of its own: with signals, exit codes and a folder.
func TestMain(m *testing.M) {
	if os.Getenv("RUN_AS_NULL") != "" {
		main()
		os.Exit(0)
	}
	os.Exit(testMain(m))
}

// testMain gives the tests a cache folder of their own.
func testMain(m *testing.M) int {
	home, err := os.MkdirTemp("", "null-test-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	// These are below the home folder, and must stay where they are.
	for _, name := range []string{"GOCACHE", "GOMODCACHE", "GOPATH"} {
		value, err := exec.Command("go", "env", name).Output()
		if err != nil {
			panic(err)
		}
		os.Setenv(name, strings.TrimSpace(string(value)))
	}
	os.Setenv("HOME", home)
	os.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	// A test binary with the race detector otherwise takes a second to exit.
	os.Setenv("GORACE", "atexit_sleep_ms=0")
	return m.Run()
}

// fakeDev stands in for a project's cmd/dev. Its first argument says what to do.
const fakeDev = `package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) == 1 {
		fmt.Println("the project's help")
		return
	}
	switch os.Args[1] {
	case "fail":
		os.Exit(3)
	case "pid":
		fmt.Println(os.Getpid())
	case "sleep": // handles no signal itself
		fmt.Println("ready")
		time.Sleep(time.Minute)
	case "ignored":
		fmt.Println(signal.Ignored(os.Interrupt), signal.Ignored(syscall.SIGHUP))
	case "crash":
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
		time.Sleep(time.Minute)
	case "echo":
		wd, _ := os.Getwd()
		fmt.Println("args", os.Args[2:])
		fmt.Println("dir", wd)
		io.Copy(os.Stdout, os.Stdin)
		fmt.Fprintln(os.Stderr, "to stderr")
	case "version":
		fmt.Println("VERSION")
	case "signals":
		signals := make(chan os.Signal, 8)
		signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		fmt.Println("ready")
		fmt.Println("got", <-signals)
		for enough := time.After(700 * time.Millisecond); ; {
			select {
			case s := <-signals:
				fmt.Println("got", s)
			case <-enough:
				fmt.Println("cleaned up")
				os.Exit(7)
			}
		}
	case "orphan":
		parent := os.Getppid()
		fmt.Println("ready")
		for os.Getppid() == parent {
			time.Sleep(10 * time.Millisecond)
		}
		os.WriteFile(os.Args[2], nil, 0o644)
	}
}
`

// newProject makes a project whose cmd/dev is source, and returns its real path.
func newProject(t *testing.T, source string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "go.mod", "module x\n\ngo 1.26.0\n")
	write(t, root, "cmd/dev/main.go", source)
	return root
}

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

// null prepares a call of null in the folder dir, in a process group of its own.
func null(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "RUN_AS_NULL=1", "PWD="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// finish runs cmd and returns how it ended.
func finish(t *testing.T, cmd *exec.Cmd) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String(), errOut.String()
}

// startReady starts cmd and waits until the project's command says it is ready.
// rest returns what it prints after that, and waits for its end.
func startReady(t *testing.T, cmd *exec.Cmd) (rest func() string) {
	t.Helper()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// A command that does not end would keep the output open, and the test with it.
	kill := func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	limit := time.AfterFunc(time.Minute, kill)
	t.Cleanup(func() { limit.Stop(); kill() })
	lines := bufio.NewReader(stdout)
	if line, err := lines.ReadString('\n'); line != "ready\n" {
		t.Fatalf("first line = %q, %v; %s", line, err, errOut.String())
	}
	return func() string {
		out, err := io.ReadAll(lines)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Wait()
		return string(out)
	}
}

func TestExitCodePassedOn(t *testing.T) {
	root := newProject(t, fakeDev)
	if code, _, stderr := finish(t, null(t, root, "fail")); code != 3 || stderr != "" {
		t.Errorf("exit code = %d, %q; want 3 and no message", code, stderr)
	}
	cmd := null(t, root, "crash")
	finish(t, cmd)
	if got := endedBy(cmd); got != syscall.SIGKILL {
		t.Errorf("a killed command ended by %v, want %v", got, syscall.SIGKILL)
	}
}

func TestPassesArgumentsInputAndOutput(t *testing.T) {
	root := newProject(t, fakeDev)
	sub := filepath.Join(root, "web", "src")
	write(t, root, "web/src/App.tsx", "")
	cmd := null(t, sub, "echo", "--fast", "two words")
	cmd.Stdin = strings.NewReader("from stdin\n")
	code, stdout, stderr := finish(t, cmd)
	want := "args [--fast two words]\ndir " + sub + "\nfrom stdin\n"
	if code != 0 || stdout != want || stderr != "to stderr\n" {
		t.Errorf("null = %d, %q, %q; want 0 and %q", code, stdout, stderr, want)
	}
}

func TestRunsThroughALinkIntoAProject(t *testing.T) {
	root := newProject(t, fakeDev)
	sub := filepath.Join(root, "web")
	write(t, root, "web/a", "")
	link := filepath.Join(t.TempDir(), "shortcut")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}
	// The real folder, from which cmd/dev finds the project too.
	if code, stdout, stderr := finish(t, null(t, link, "echo")); code != 0 || !strings.Contains(stdout, "dir "+sub+"\n") {
		t.Errorf("null = %d, %q, %q; want it to run in %s", code, stdout, stderr, sub)
	}
}

func TestWithoutArgumentsTheProjectAnswers(t *testing.T) {
	root := newProject(t, fakeDev)
	if code, stdout, _ := finish(t, null(t, root)); code != 0 || stdout != "the project's help\n" {
		t.Errorf("null = %d, %q; want the project's help", code, stdout)
	}
}

func TestOutsideAProject(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"-h"}} {
		code, stdout, stderr := finish(t, null(t, dir, args...))
		if code != 0 || !strings.Contains(stdout, "null check") || stderr != "" {
			t.Errorf("null %v = %d, %q, %q; want 0 and the help", args, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"check"}, {"something"}, {"help", "check"}} {
		code, stdout, stderr := finish(t, null(t, dir, args...))
		if code != 2 || !strings.Contains(stderr, "not inside a nullstack project") || stdout != "" {
			t.Errorf("null %v = %d, %q, %q; want 2", args, code, stdout, stderr)
		}
	}
}

func TestBuildFailure(t *testing.T) {
	root := newProject(t, "package main\n\nfunc main() { oops }\n")
	code, stdout, stderr := finish(t, null(t, root, "fail"))
	if code != 1 || !strings.Contains(stderr, "undefined: oops") || stdout != "" {
		t.Errorf("null = %d, %q, %q; want 1 and Go's message", code, stdout, stderr)
	}
}

func TestKilledBuild(t *testing.T) {
	root := newProject(t, fakeDev)
	cmd := null(t, root, "check")
	cmd.Env = append(cmd.Env, fakeGo(t, "kill -9 $$\n"))
	if code, _, stderr := finish(t, cmd); code != 1 || !strings.Contains(stderr, "killed") {
		t.Errorf("null = %d, %q; want 1 and what happened to Go", code, stderr)
	}
}

func TestWithoutGo(t *testing.T) {
	root := newProject(t, fakeDev)
	cmd := null(t, root, "check")
	cmd.Env = append(cmd.Env, "PATH="+t.TempDir())
	code, _, stderr := finish(t, cmd)
	if code != 1 || !strings.Contains(stderr, "Go 1.26.0") || !strings.Contains(stderr, "https://go.dev/dl") {
		t.Errorf("null = %d, %q; want 1, the needed version and where to get it", code, stderr)
	}
}

// endedBy returns the signal that ended cmd, or 0.
func endedBy(cmd *exec.Cmd) syscall.Signal {
	if status := cmd.ProcessState.Sys().(syscall.WaitStatus); status.Signaled() {
		return status.Signal()
	}
	return 0
}

// cached returns what null keeps for all projects under the name.
func cached(t *testing.T, name string) []string {
	t.Helper()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	found, err := filepath.Glob(filepath.Join(cache, "nullstack", "dev", "*", name))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// newBuild returns the binary that the call added to the cache.
func newBuild(t *testing.T, call func()) string {
	t.Helper()
	before := cached(t, "dev")
	call()
	added := slices.DeleteFunc(cached(t, "dev"), func(path string) bool { return slices.Contains(before, path) })
	if len(added) != 1 {
		t.Fatalf("new builds in the cache = %v, want one", added)
	}
	return added[0]
}

func version(t *testing.T, root, want string) {
	t.Helper()
	if code, stdout, stderr := finish(t, null(t, root, "version")); code != 0 || stdout != want+"\n" {
		t.Fatalf("null = %d, %q, %q; want %s", code, stdout, stderr, want)
	}
}

func TestBuildsOnlyWhatChanged(t *testing.T) {
	root := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	binary := newBuild(t, func() { version(t, root, "one") })
	first, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	// macOS checks a new file when it first runs, which takes a while.
	version(t, root, "one")
	if again, err := os.Stat(binary); err != nil || !os.SameFile(first, again) {
		t.Errorf("the same sources gave a new file, %v", err)
	}

	write(t, root, "cmd/dev/main.go", strings.Replace(fakeDev, "VERSION", "two", 1))
	version(t, root, "two")
}

// A new build takes the place of the old one in one step: calls at the same time
// find a whole binary, and what runs the old one keeps its file.
func TestReplacesTheBinaryAtOnce(t *testing.T) {
	root := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	var running *exec.Cmd
	var rest func() string
	binary := newBuild(t, func() {
		running = null(t, root, "signals")
		rest = startReady(t, running)
	})
	old, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}

	write(t, root, "cmd/dev/main.go", strings.Replace(fakeDev, "VERSION", "two", 1))
	// Everything a call could have found at the path, from before the build until
	// after it.
	watching, done, seen := make(chan struct{}), make(chan struct{}), make(chan [][]byte)
	go func() {
		var found [][]byte
		for last := false; ; {
			content, _ := os.ReadFile(binary) // empty if the file is missing
			if len(found) == 0 {
				close(watching)
			}
			if len(found) == 0 || !bytes.Equal(found[len(found)-1], content) {
				found = append(found, content)
			}
			if last {
				seen <- found
				return
			}
			select {
			case <-done:
				last = true
			default:
			}
		}
	}()
	<-watching
	version(t, root, "two")
	close(done)
	found := <-seen

	if len(found) != 2 || !bytes.Equal(found[0], old) {
		t.Errorf("the path held %d different contents, want the old build and then the new one", len(found))
	}
	if now, err := os.Stat(binary); err != nil || os.SameFile(first, now) {
		t.Errorf("the old file was written over, %v", err)
	}
	running.Process.Signal(syscall.SIGTERM)
	if out := rest(); !strings.Contains(out, "cleaned up") {
		t.Errorf("the call that was running before gave %q", out)
	}
}

func TestForgetsRemovedProjects(t *testing.T) {
	kept := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	stays := newBuild(t, func() { version(t, kept, "one") })
	removed := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	goes := newBuild(t, func() { version(t, removed, "one") })
	if err := os.RemoveAll(removed); err != nil {
		t.Fatal(err)
	}

	// Any call cleans up, here one of a third project.
	version(t, newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1)), "one")
	if _, err := os.Stat(filepath.Dir(goes)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the build of a removed project is still there: %v", err)
	}
	if _, err := os.Stat(stays); err != nil {
		t.Errorf("the build of a project that exists is gone: %v", err)
	}
}

func TestCallsAtTheSameTime(t *testing.T) {
	root := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	results := make(chan string)
	for range 6 {
		cmd := null(t, root, "version")
		go func() {
			out, err := cmd.CombinedOutput()
			results <- string(out) + strconv.FormatBool(err == nil)
		}()
	}
	for range 6 {
		if got := <-results; got != "one\ntrue" {
			t.Errorf("a call at the same time gave %q", got)
		}
	}
}

// null does not stay between the caller and the command, so signals, job control
// and exit codes are those of the command itself.
func TestBecomesTheCommand(t *testing.T) {
	root := newProject(t, fakeDev)
	cmd := null(t, root, "pid")
	code, stdout, stderr := finish(t, cmd)
	if want := strconv.Itoa(cmd.Process.Pid) + "\n"; code != 0 || stdout != want {
		t.Errorf("null = %d, %q, %q; want the command to be the same process, %q", code, stdout, stderr, want)
	}
}

func TestSignals(t *testing.T) {
	root := newProject(t, fakeDev)
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(s.String(), func(t *testing.T) {
			handled := null(t, root, "signals")
			rest := startReady(t, handled)
			syscall.Kill(-handled.Process.Pid, s) // as Ctrl+C in a terminal does
			want := "got " + s.String() + "\ncleaned up\n"
			if out, code := rest(), handled.ProcessState.ExitCode(); out != want || code != 7 {
				t.Errorf("the command printed %q and ended with %d; want %q and 7", out, code, want)
			}

			// A command without a handler of its own must have the default again.
			plain := null(t, root, "sleep")
			rest = startReady(t, plain)
			plain.Process.Signal(s)
			rest()
			if got := endedBy(plain); got != s {
				t.Errorf("the command ended by %v, want %v", got, s)
			}
		})
	}
}

// As nohup, and a shell for what it runs in the background, ask for.
func TestIgnoredSignalsStayIgnored(t *testing.T) {
	root := newProject(t, fakeDev)
	cmd := null(t, root)
	cmd.Path, cmd.Args = "/bin/sh", []string{"sh", "-c", `trap "" INT HUP; exec "$0" ignored`, os.Args[0]}
	if code, stdout, stderr := finish(t, cmd); code != 0 || stdout != "true true\n" {
		t.Errorf("null = %d, %q, %q; want both signals still ignored", code, stdout, stderr)
	}
}

// cmd/dev stops when the program that started it is gone. After null has become
// cmd/dev, that is the caller of null.
func TestSeesThatTheCallerIsGone(t *testing.T) {
	root := newProject(t, fakeDev)
	gone := filepath.Join(t.TempDir(), "gone")
	cmd := null(t, root)
	cmd.Path, cmd.Args = "/bin/sh", []string{"sh", "-c", `"$0" orphan "$1"; true`, os.Args[0], gone}
	rest := startReady(t, cmd)
	cmd.Process.Kill()
	rest() // ends once every process that holds the output is gone
	if _, err := os.Stat(gone); err != nil {
		t.Errorf("the command did not see that its caller is gone: %v", err)
	}
}

// fakeGo puts a shell script in the place of go. It returns the PATH for it.
func fakeGo(t *testing.T, script string) string {
	t.Helper()
	tools := t.TempDir()
	write(t, tools, "go", "#!/bin/sh\n"+script)
	if err := os.Chmod(filepath.Join(tools, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + tools + ":/bin:/usr/bin"
}

func TestStoppedWhileBuilding(t *testing.T) {
	root := newProject(t, fakeDev)
	path := fakeGo(t, "echo ready\nexec sleep 60\n")
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		cmd := null(t, root, "check")
		cmd.Env = append(cmd.Env, path)
		// Go's messages, and with them what this fake prints, go to standard error.
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		lines := bufio.NewReader(stderr)
		if line, err := lines.ReadString('\n'); line != "ready\n" {
			t.Fatalf("first line = %q, %v", line, err)
		}
		begin := time.Now()
		cmd.Process.Signal(s)
		io.Copy(io.Discard, lines)
		cmd.Wait()
		if code := cmd.ProcessState.ExitCode(); code != 128+int(s) || time.Since(begin) > 10*time.Second {
			t.Errorf("null ended with %d after %s; want %d at once", code, time.Since(begin), 128+int(s))
		}
		if left := cached(t, "build-*"); len(left) != 0 {
			t.Errorf("left behind: %v", left)
		}
	}
}

// A signal that arrives after Go has ended, and before the command takes over,
// still ends null, and the command does not run on.
func TestSignalAfterTheBuild(t *testing.T) {
	root := newProject(t, fakeDev)
	// The fourth argument of go is where the build goes. This one is large, so
	// that null is still reading it when the signal arrives.
	path := fakeGo(t, `printf '#!/bin/sh\nsleep 5\necho ran\nexit 0\n' > "$4"
dd if=/dev/zero bs=1048576 count=64 >> "$4" 2>/dev/null
chmod +x "$4"
(sleep 0.01; kill -TERM $PPID) > /dev/null 2>&1 &
`)
	for range 5 {
		cmd := null(t, root, "check")
		cmd.Env = append(cmd.Env, path)
		code, stdout, stderr := finish(t, cmd)
		if code != 128+int(syscall.SIGTERM) && endedBy(cmd) != syscall.SIGTERM || stdout != "" {
			t.Fatalf("null = %d, %q, %q; want it stopped by the signal", code, stdout, stderr)
		}
	}
}
