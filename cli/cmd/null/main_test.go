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
		stage()
		stageServer()
		main()
		os.Exit(0)
	}
	os.Exit(testMain(m))
}

// stage makes something happen between the build and the command taking over, or
// after an update.
func stage() {
	if limit, err := time.ParseDuration(os.Getenv("NPM_LIMIT")); err == nil {
		npmLimit = limit
	}
	switch {
	case os.Getenv("SIGNAL_AFTER_UPDATE") != "":
		afterUpdate = func() { syscall.Kill(os.Getpid(), syscall.SIGTERM) }
	case os.Getenv("SIGNAL_AFTER_BUILD") != "":
		afterBuild = func() { syscall.Kill(os.Getpid(), syscall.SIGTERM) }
	case os.Getenv("HOLD_AFTER_BUILD") != "":
		afterBuild = func() {
			release := os.Getenv("HOLD_AFTER_BUILD")
			os.WriteFile(release+".held", nil, 0o644)
			for start := time.Now(); time.Since(start) < time.Minute; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(release); err == nil {
					return
				}
			}
		}
	}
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
	case "platform":
		fmt.Println(os.Getenv("GOOS"), os.Getenv("GOARCH"))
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
	case "which":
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
	code, stdout, _ := finish(t, null(t, root))
	if below, ok := strings.CutPrefix(stdout, "the project's help\n\nServer\n"); code != 0 || !ok || !strings.Contains(below, "  setup ") || strings.Contains(below, "  new ") {
		t.Errorf("null = %d, %q; want the project's help, and below it the commands for its server", code, stdout)
	}
}

func TestOutsideAProject(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"-h"}} {
		code, stdout, stderr := finish(t, null(t, dir, args...))
		if code != 0 || !strings.Contains(stdout, "null new shop") || stderr != "" {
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
	before := cached(t, "dev-*")
	call()
	added := slices.DeleteFunc(cached(t, "dev-*"), func(path string) bool { return slices.Contains(before, path) })
	if len(added) != 1 {
		t.Fatalf("new builds in the cache = %v, want one", added)
	}
	return added[0]
}

func version(t *testing.T, root, want string) {
	t.Helper()
	if code, stdout, stderr := finish(t, null(t, root, "which")); code != 0 || stdout != want+"\n" {
		t.Fatalf("null = %d, %q, %q; want %s", code, stdout, stderr, want)
	}
}

// age sets the time a file or folder was last changed to two days ago.
func age(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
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
	age(t, binary)
	version(t, root, "one")
	again, err := os.Stat(binary)
	if err != nil || !os.SameFile(first, again) {
		t.Fatalf("the same sources gave a new file, %v", err)
	}
	// Old builds are removed by their age, so one in use has to stay fresh.
	if time.Since(again.ModTime()) > time.Hour {
		t.Errorf("the build in use is dated %s", again.ModTime())
	}

	write(t, root, "cmd/dev/main.go", strings.Replace(fakeDev, "VERSION", "two", 1))
	version(t, root, "two")
}

// A build has a path of its own, which is never written over.
func TestAChangeLeavesTheOldBuild(t *testing.T) {
	root := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	old := newBuild(t, func() { version(t, root, "one") })
	content, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.Stat(old)
	if err != nil {
		t.Fatal(err)
	}

	write(t, root, "cmd/dev/main.go", strings.Replace(fakeDev, "VERSION", "two", 1))
	newBuild(t, func() { version(t, root, "two") })

	now, err := os.Stat(old)
	if err != nil || !os.SameFile(first, now) {
		t.Fatalf("the old build is gone or replaced, %v", err)
	}
	if got, err := os.ReadFile(old); err != nil || !bytes.Equal(got, content) {
		t.Errorf("the old build was written over, %v", err)
	}
}

// Calls of one project can build different things at the same time: the sources
// change, or a slow build of older sources ends late.
func TestEachCallRunsWhatItBuilt(t *testing.T) {
	root := newProject(t, fakeDev)
	path := fakeGo(t, `printf '#!/bin/sh\necho %s\n' "$BUILDS" > "$4"; chmod +x "$4"`+"\n")
	call := func(builds string) *exec.Cmd {
		cmd := null(t, root, "check")
		cmd.Env = append(cmd.Env, path, "BUILDS="+builds)
		return cmd
	}
	release := filepath.Join(t.TempDir(), "release")
	first := call("first")
	first.Env = append(first.Env, "HOLD_AFTER_BUILD="+release)
	var out bytes.Buffer
	first.Stdout, first.Stderr = &out, &out
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-first.Process.Pid, syscall.SIGKILL) })
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(release + ".held"); err == nil {
			break
		} else if time.Since(start) > 30*time.Second {
			t.Fatalf("the first call did not get to the end of its build: %s", out.String())
		}
	}

	if code, stdout, stderr := finish(t, call("second")); code != 0 || stdout != "second\n" {
		t.Errorf("the second call = %d, %q, %q", code, stdout, stderr)
	}
	write(t, filepath.Dir(release), "release", "")
	if err := first.Wait(); err != nil || out.String() != "first\n" {
		t.Errorf("the first call = %v, %q; want what it built itself", err, out.String())
	}
}

func TestRemovesWhatIsOld(t *testing.T) {
	root := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	one := newBuild(t, func() { version(t, root, "one") })
	write(t, root, "cmd/dev/main.go", strings.Replace(fakeDev, "VERSION", "two", 1))
	two := newBuild(t, func() { version(t, root, "two") })
	// Left by calls that were killed, one long ago and one just now.
	dir := filepath.Dir(one)
	for _, name := range []string{"build-old/dev", "build-new/dev"} {
		write(t, dir, name, "")
	}
	t.Cleanup(func() { os.RemoveAll(filepath.Join(dir, "build-new")) })
	age(t, filepath.Join(dir, "build-old"))

	// A build that is not old may be about to run.
	version(t, root, "two")
	if _, err := os.Stat(one); err != nil {
		t.Errorf("a build that was just used is gone: %v", err)
	}
	age(t, one)
	version(t, root, "two")
	for path, want := range map[string]bool{
		one: false, two: true, filepath.Join(dir, "build-old"): false, filepath.Join(dir, "build-new"): true,
	} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s: %v, want it there: %t", path, err, want)
		}
	}
}

// The commands run on this computer, whatever the caller builds for.
func TestBuildsForThisComputer(t *testing.T) {
	root := newProject(t, fakeDev)
	cmd := null(t, root, "platform")
	cmd.Env = append(cmd.Env, "GOOS=plan9", "GOARCH=386")
	if code, stdout, stderr := finish(t, cmd); code != 0 || stdout != "plan9 386\n" {
		t.Errorf("null = %d, %q, %q; want the command to run, with the caller's settings", code, stdout, stderr)
	}
}

func TestLongProjectName(t *testing.T) {
	root := filepath.Join(newProject(t, fakeDev), strings.Repeat("a", 250))
	write(t, root, "go.mod", "module x\n\ngo 1.26.0\n")
	write(t, root, "cmd/dev/main.go", strings.Replace(fakeDev, "VERSION", "long", 1))
	version(t, root, "long")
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

// A project that is left alone keeps no space either. Its next call builds again.
func TestForgetsWhatIsUnused(t *testing.T) {
	project := func() (root, folder string) {
		root = newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
		return root, filepath.Dir(newBuild(t, func() { version(t, root, "one") }))
	}
	_, unused := project()
	_, recent := project()
	unknown := filepath.Join(filepath.Dir(unused), "lost-0123456789abcdef") // without the project's name
	foreign := filepath.Join(filepath.Dir(unused), "notes")
	outside := t.TempDir()
	write(t, outside, "file", "")
	link := filepath.Join(filepath.Dir(unused), "link-0123456789abcdef")
	if err := errors.Join(os.Mkdir(unknown, 0o700), os.Mkdir(foreign, 0o700), os.Symlink(outside, link)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(link); os.Remove(foreign) })
	for path, days := range map[string]int{unused: 31, unknown: 31, foreign: 31, outside: 31, recent: 29} {
		then := time.Now().AddDate(0, 0, -days)
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
	}
	project()
	for path, want := range map[string]bool{unused: false, unknown: false, recent: true, foreign: true, link: true, filepath.Join(outside, "file"): true} {
		if _, err := os.Lstat(path); (err == nil) != want {
			t.Errorf("%s: %v, want it there: %t", path, err, want)
		}
	}
}

func TestCallsAtTheSameTime(t *testing.T) {
	root := newProject(t, strings.Replace(fakeDev, "VERSION", "one", 1))
	results := make(chan string)
	for range 6 {
		cmd := null(t, root, "which")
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
// still ends null, and the command does not run.
func TestSignalAfterTheBuild(t *testing.T) {
	root := newProject(t, fakeDev)
	path := fakeGo(t, `printf '#!/bin/sh\necho ran\n' > "$4"; chmod +x "$4"`+"\n")
	for range 20 {
		cmd := null(t, root, "check")
		cmd.Env = append(cmd.Env, path, "SIGNAL_AFTER_BUILD=1")
		code, stdout, stderr := finish(t, cmd)
		if code != 128+int(syscall.SIGTERM) && endedBy(cmd) != syscall.SIGTERM || stdout != "" {
			t.Fatalf("null = %d, %q, %q; want it stopped by the signal", code, stdout, stderr)
		}
	}
}

// Interrupted, Go leaves its work folder behind, so it gets one that null removes.
func TestStoppedBuildLeavesNoWorkFolder(t *testing.T) {
	root := newProject(t, fakeDev)
	path := fakeGo(t, `mkdir "$GOTMPDIR/go-build1" && echo "$GOTMPDIR"
exec sleep 60
`)
	tmp := t.TempDir()
	cmd := null(t, root, "check")
	cmd.Env = append(cmd.Env, path, "TMPDIR="+tmp)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	lines := bufio.NewReader(stderr)
	line, err := lines.ReadString('\n')
	work := strings.TrimSpace(line)
	if err != nil || !filepath.IsAbs(work) {
		t.Fatalf("Go's work folder = %q, %v", line, err)
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	io.Copy(io.Discard, lines)
	cmd.Wait()
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the work folder %s is still there: %v", work, err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "go-build*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
