package log

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// line is a log entry of exactly n bytes that tells who wrote it and when.
func line(writer string, seq, n int) string {
	head := fmt.Sprintf(`{"writer":%q,"seq":%d,"pad":"`, writer, seq)
	return head + strings.Repeat("x", n-len(head)-3) + "\"}\n"
}

type entry struct {
	Writer string `json:"writer"`
	Seq    int    `json:"seq"`
}

// openTest opens a log file whose complaints the test can read.
func openTest(t *testing.T, path string, maxSize int64, maxFiles int) (io.WriteCloser, *strings.Builder) {
	t.Helper()
	w, err := OpenFile(path, maxSize, maxFiles)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	var errOut strings.Builder
	w.(*file).errOut = &errOut
	return w, &errOut
}

func write(t *testing.T, w io.Writer, s string) {
	t.Helper()
	if n, err := io.WriteString(w, s); err != nil || n != len(s) {
		t.Fatalf("Write = %d, %v; want %d", n, err, len(s))
	}
}

// logFiles returns the names of the log files, without the lock file.
func logFiles(t *testing.T, path string) []string {
	t.Helper()
	all, err := filepath.Glob(path + "*")
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(name string) bool { return name == path+".lock" })
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// entries parses a file, in which every line has to be complete JSON.
func entries(t *testing.T, path string) []entry {
	t.Helper()
	content := read(t, path)
	if content != "" && !strings.HasSuffix(content, "\n") {
		t.Errorf("%s ends in the middle of a line", path)
	}
	var all []entry
	for l := range strings.Lines(content) {
		var e entry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Errorf("%s: broken line %q: %v", path, l, err)
		}
		all = append(all, e)
	}
	return all
}

func TestRotates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, errOut := openTest(t, path, 1000, 3)
	for i := range 50 { // five files' worth
		write(t, w, line("a", i, 100))
	}
	if got, want := logFiles(t, path), []string{path, path + ".1", path + ".2"}; !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	// The newest lines are in app.log, older ones in .1 and then .2.
	for name, first := range map[string]int{path: 40, path + ".1": 30, path + ".2": 20} {
		got := entries(t, name)
		if len(got) != 10 || got[0].Seq != first || got[len(got)-1].Seq != first+9 {
			t.Errorf("%s has %v, want lines %d to %d", name, got, first, first+9)
		}
	}
	if errOut.Len() > 0 {
		t.Errorf("standard error = %q, want nothing", errOut)
	}
}

func TestLinesStayWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, _ := openTest(t, path, 2000, 3)
	l := New(w)
	var writers sync.WaitGroup
	for g := range 4 {
		writers.Go(func() {
			for i := range 100 {
				l.Info("row", "writer", strconv.Itoa(g), "seq", i, "pad", strings.Repeat("x", (i*37)%300))
			}
		})
	}
	writers.Wait()
	files := logFiles(t, path)
	if len(files) != 3 {
		t.Fatalf("files = %q, want three", files)
	}
	for _, name := range files {
		if size := len(read(t, name)); size > 2000 {
			t.Errorf("%s has %d bytes, want at most 2000", name, size)
		}
		entries(t, name)
	}
}

func TestContinuesAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, _ := openTest(t, path, 1000, 3)
	for i := range 6 {
		write(t, w, line("a", i, 100))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w, _ = openTest(t, path, 1000, 3)
	for i := 6; i < 10; i++ {
		write(t, w, line("a", i, 100))
	}
	if got := entries(t, path); len(got) != 10 || got[0].Seq != 0 {
		t.Fatalf("app.log has %v, want the old lines and the new ones", got)
	}
	write(t, w, line("a", 10, 100))
	if got := entries(t, path); len(got) != 1 || len(entries(t, path+".1")) != 10 {
		t.Errorf("app.log has %v, want only the line that no longer fit", got)
	}
}

func TestLongLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, errOut := openTest(t, path, 1000, 3)
	long := line("a", 1, 2500)
	write(t, w, long) // to an empty file, which is not rotated
	if got := logFiles(t, path); len(got) != 1 || read(t, path) != long {
		t.Fatalf("files = %q, want the line alone in app.log", got)
	}
	write(t, w, line("a", 2, 100))
	write(t, w, long)
	write(t, w, line("a", 3, 100))
	if read(t, path+".1") != long || read(t, path+".2") != line("a", 2, 100) || read(t, path) != line("a", 3, 100) {
		t.Errorf("want the long line whole in a file of its own, got %q", logFiles(t, path))
	}
	if errOut.Len() > 0 {
		t.Errorf("standard error = %q, want nothing", errOut)
	}
}

func TestPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, _ := openTest(t, path, 200, 3)
	for i := range 10 {
		write(t, w, line("a", i, 100))
	}
	all, err := filepath.Glob(path + "*")
	if err != nil || len(all) != 4 {
		t.Fatalf("files = %q, %v; want three logs and the lock", all, err)
	}
	for _, name := range all {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s has mode %o, want 600", name, mode)
		}
	}
}

// wantFallback writes a line that cannot reach the file.
func wantFallback(t *testing.T, w io.Writer, errOut *strings.Builder, s string) {
	t.Helper()
	before := errOut.Len()
	if n, err := io.WriteString(w, s); err == nil || n != 0 {
		t.Errorf("Write = %d, %v; want an error", n, err)
	}
	if !strings.HasSuffix(errOut.String()[before:], s) {
		t.Errorf("standard error = %q, want it to end with the line", errOut.String()[before:])
	}
}

func explanations(errOut *strings.Builder) int {
	return strings.Count(errOut.String(), "cannot write the log file")
}

func TestWriteFailureKeepsAppRunning(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "logs")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "app.log")
	w, errOut := openTest(t, path, 1000, 3)
	write(t, w, line("a", 1, 100))

	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < 5; i++ {
		wantFallback(t, w, errOut, line("a", i, 100))
	}
	if got := explanations(errOut); got != 1 {
		t.Errorf("explained %d times, want once: %s", got, errOut)
	}

	// The next write tries again, and a later failure is explained again.
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, w, line("a", 5, 100))
	if got := entries(t, path); len(got) != 1 || got[0].Seq != 5 {
		t.Errorf("app.log has %v, want the line written after the folder came back", got)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	wantFallback(t, w, errOut, line("a", 6, 100))
	if got := explanations(errOut); got != 2 {
		t.Errorf("explained %d times, want twice: %s", got, errOut)
	}
}

func TestFailedRotationDoesNotGrowTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, errOut := openTest(t, path, 200, 3)
	// A folder that is not empty cannot be replaced by a file.
	if err := os.MkdirAll(filepath.Join(path+".1", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, w, line("a", 1, 100))
	write(t, w, line("a", 2, 100))
	if err := os.Mkdir(path+".2", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path+".2", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantFallback(t, w, errOut, line("a", 3, 100))
	if got := len(read(t, path)); got != 200 {
		t.Errorf("app.log has %d bytes, want 200", got)
	}
}

func TestReopensAFileThatWasMovedAway(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, _ := openTest(t, path, 1000, 3)
	write(t, w, line("a", 1, 100))
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	write(t, w, line("a", 2, 100))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write(t, w, line("a", 3, 100))
	if read(t, path) != line("a", 3, 100) || read(t, path+".moved") != line("a", 1, 100) {
		t.Error("lines did not follow the path")
	}
}

// Another process that is stopped while it holds the lock must not stop this one.
func TestStuckLockDoesNotBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, errOut := openTest(t, path, 1000, 3)
	for i := range 10 {
		write(t, w, line("a", i, 100))
	}
	other, err := os.Open(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	f := w.(*file)
	f.lockWait = time.Millisecond
	wantFallback(t, w, errOut, line("a", 0, 100))
	f.lockWait = time.Hour // only the first line may wait
	written := make(chan struct{})
	go func() {
		defer close(written)
		for i := 1; i < 100; i++ {
			wantFallback(t, w, errOut, line("a", i, 100))
		}
	}()
	select {
	case <-written:
	case <-time.After(patience):
		t.Fatal("a later line waits for the lock again")
	}
	if got := explanations(errOut); got != 1 {
		t.Errorf("explained %d times, want once", got)
	}
	if err := syscall.Flock(int(other.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	write(t, w, line("a", 100, 100))
	if read(t, path) != line("a", 100, 100) || len(entries(t, path+".1")) != 10 {
		t.Error("want the file rotated once the lock was free")
	}
}

func TestWriteAfterClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, errOut := openTest(t, path, 1000, 3)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	wantFallback(t, w, errOut, line("a", 1, 100))
	if got := read(t, path); got != "" {
		t.Errorf("app.log = %q, want nothing", got)
	}
	if err := w.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
}

func TestOpenFileFails(t *testing.T) {
	folder := t.TempDir()
	pipe := filepath.Join(folder, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(folder, "missing", "app.log")
	for _, path := range []string{missing, folder, pipe, os.DevNull} {
		opened := make(chan error, 1)
		go func() {
			w, err := OpenFile(path, 1000, 3)
			if err == nil {
				w.Close()
			}
			opened <- err
		}()
		select {
		case err := <-opened:
			if err == nil {
				t.Errorf("OpenFile(%q) succeeded", path)
			}
		case <-time.After(patience):
			t.Fatalf("OpenFile(%q) hangs", path)
		}
	}
	if _, err := os.Stat(filepath.Dir(missing)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the missing folder was created")
	}
}

// patience is how long a test waits for what should happen at once, long enough
// for a machine that is busy with other things.
const patience = 30 * time.Second

// helper runs this test binary again as another process.
type helper struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
	stderr *strings.Builder
}

func startHelper(t *testing.T, env ...string) helper {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), env...)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	cmd.WaitDelay = patience
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return helper{cmd, input, bufio.NewReader(output), &stderr}
}

func (h helper) await(t *testing.T, word string) {
	t.Helper()
	if got, err := h.output.ReadString('\n'); got != word+"\n" {
		t.Fatalf("helper said %q, %v; want %q: %s", got, err, word, h.stderr)
	}
}

func (h helper) send(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(h.input, "go\n"); err != nil {
		t.Fatal(err)
	}
}

func (h helper) finish(t *testing.T) {
	t.Helper()
	if _, err := io.Copy(io.Discard, h.output); err != nil {
		t.Fatal(err)
	}
	if err := h.cmd.Wait(); err != nil || h.stderr.Len() > 0 {
		t.Fatalf("helper: %v: %s", err, h.stderr)
	}
}

// TestHelperProcess is not a test: it is the other process of the tests below.
func TestHelperProcess(t *testing.T) {
	path := os.Getenv("HELPER_LOG")
	if path == "" {
		return
	}
	number := func(name string) int {
		n, _ := strconv.Atoi(os.Getenv(name))
		return n
	}
	input := bufio.NewReader(os.Stdin)
	w, err := OpenFile(path, int64(number("HELPER_SIZE")), number("HELPER_FILES"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// However busy the machine, no line may miss the file for want of the lock.
	w.(*file).lockWait = patience
	name, lines := os.Getenv("HELPER_NAME"), number("HELPER_LINES")

	if name == "full" {
		// Like a full disk: a write ends in the middle of the line.
		signal.Ignore(syscall.SIGXFSZ)
		var unlimited syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &unlimited); err != nil {
			t.Fatal(err)
		}
		write(t, w, line(name, 1, 100))
		limit := unlimited
		limit.Cur = 150
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}
		w.(*file).errOut = io.Discard
		if _, err := io.WriteString(w, line(name, 2, 100)); err == nil {
			t.Fatal("the write did not fail")
		}
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &unlimited); err != nil {
			t.Fatal(err)
		}
		write(t, w, line(name, 3, 100))
		write(t, w, line(name, 4, 100))
		return
	}

	// Both write at once; their last lines come when neither writes anything else.
	step := func(say string) {
		fmt.Println(say)
		if _, err := input.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	step("ready")
	write(t, w, line(name, 0, 100))
	step("first")
	for i := 1; i < lines-1; i++ {
		write(t, w, line(name, i, 100+i%7*20))
	}
	step("written")
	write(t, w, line(name, lines-1, 100))
}

// runTwo lets two processes write to one path at the same time, as in a deploy
// overlap, and returns the entries of each file.
func runTwo(t *testing.T, path string, size, files, lines int) map[string][]entry {
	t.Helper()
	var writers []helper
	for _, name := range []string{"old", "new"} {
		writers = append(writers, startHelper(t, "HELPER_LOG="+path, "HELPER_NAME="+name,
			"HELPER_SIZE="+strconv.Itoa(size), "HELPER_FILES="+strconv.Itoa(files), "HELPER_LINES="+strconv.Itoa(lines)))
	}
	for _, w := range writers {
		w.await(t, "ready")
	}
	// The first lines in turn, so that both are in one file however the processes
	// are scheduled.
	for _, w := range writers {
		w.send(t)
		w.await(t, "first")
	}
	for _, w := range writers {
		w.send(t)
	}
	for _, w := range writers {
		w.await(t, "written")
	}
	for _, w := range writers {
		w.send(t)
	}
	for _, w := range writers {
		w.finish(t)
	}
	all := map[string][]entry{}
	for _, name := range logFiles(t, path) {
		// Both may write in the same instant, so a line of the other one, of at
		// most 220 bytes, can go over.
		if got := len(read(t, name)); got > size+220 {
			t.Errorf("%s has %d bytes, want about %d at most", name, got, size)
		}
		all[name] = entries(t, name)
	}
	return all
}

func TestTwoProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	files := runTwo(t, path, 4000, 3, 1000)
	if len(files) != 3 {
		t.Errorf("files = %d, want 3", len(files))
	}
	last := map[string]bool{}
	for _, all := range files {
		for _, e := range all {
			if e.Seq == 999 {
				last[e.Writer] = true
			}
		}
	}
	if !last["old"] || !last["new"] {
		t.Errorf("last lines present = %v, want both", last)
	}
}

// With room for every file, nothing may be lost, and no process may rotate a file
// that the other one has just rotated.
func TestTwoProcessesLoseNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	files := runTwo(t, path, 4000, 200, 1000)
	seen := map[entry]int{}
	mixed := 0
	for name, all := range files {
		writers := map[string]bool{}
		for _, e := range all {
			seen[e]++
			writers[e.Writer] = true
		}
		if len(writers) == 2 {
			mixed++
		}
		if got := len(read(t, name)); name != path && got <= 4000-220 {
			t.Errorf("%s was rotated with only %d bytes", name, got)
		}
	}
	for _, writer := range []string{"old", "new"} {
		for i := range 1000 {
			if n := seen[entry{writer, i}]; n != 1 {
				t.Fatalf("line %d of %s is there %d times", i, writer, n)
			}
		}
	}
	if mixed == 0 {
		t.Error("no file has lines of both processes")
	}
}

// A full disk can take a part of a line. Cutting it off could take a line of the
// other process with it, so the next line starts on a new one instead.
func TestLineAfterAPartialOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	h := startHelper(t, "HELPER_LOG="+path, "HELPER_NAME=full", "HELPER_SIZE=1000", "HELPER_FILES=3")
	h.finish(t)
	want := line("full", 1, 100) + line("full", 2, 100)[:50] + "\n" + line("full", 3, 100) + line("full", 4, 100)
	if got := read(t, path); got != want {
		t.Errorf("app.log = %q, want %q", got, want)
	}
}

func TestStartsAfterAPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(path, []byte(`{"writer":"a"`), 0o600); err != nil {
		t.Fatal(err)
	}
	w, _ := openTest(t, path, 1000, 3)
	write(t, w, line("a", 1, 100))
	if got, want := read(t, path), `{"writer":"a"`+"\n"+line("a", 1, 100); got != want {
		t.Errorf("app.log = %q, want %q", got, want)
	}
}

// holdLock takes the lock as a process that is rotating does.
func holdLock(t *testing.T, path string) *os.File {
	t.Helper()
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return lock
}

// A deploy must not fail because the old instance is just rotating, or hangs
// while it does.
func TestOpensWhileTheLockIsHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	holdLock(t, path)
	w, errOut := openTest(t, path, 1000, 3)
	write(t, w, line("a", 1, 100))
	if read(t, path) != line("a", 1, 100) || errOut.Len() > 0 {
		t.Errorf("app.log = %q, standard error = %q; want the line in the file", read(t, path), errOut)
	}
}

func TestOpenFileNeedsALock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.Mkdir(path+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFile(path, 1000, 3); err == nil {
		t.Error("OpenFile succeeded without a lock file")
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	// As on a file system that has no locks.
	replaceFlock(t, func(int, int) error { return syscall.ENOTSUP })
	if _, err := OpenFile(path, 1000, 3); !errors.Is(err, syscall.ENOTSUP) {
		t.Errorf("OpenFile = %v, want %v", err, syscall.ENOTSUP)
	}
}

func replaceFlock(t *testing.T, with func(fd, how int) error) {
	t.Cleanup(func() { flock = syscall.Flock })
	flock = with
}

// A lock on a file that was removed meanwhile shuts nobody out.
func TestLocksTheFileAtThePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, _ := openTest(t, path, 1000, 3)
	removed := false
	replaceFlock(t, func(fd, how int) error {
		if !removed {
			removed = true
			if err := os.Remove(path + ".lock"); err != nil {
				t.Error(err)
			}
		}
		return syscall.Flock(fd, how)
	})
	lock, err := w.(*file).acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	held, err := lock.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if there, err := os.Stat(path + ".lock"); err != nil || !os.SameFile(held, there) {
		t.Errorf("the lock is on a file that is not at the path: %v", err)
	}
}

func TestOneFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, _ := openTest(t, path, 200, 1)
	for i := range 5 {
		write(t, w, line("a", i, 100))
	}
	if got := logFiles(t, path); len(got) != 1 || read(t, path) != line("a", 4, 100) {
		t.Errorf("files = %q, want only app.log with the newest line", got)
	}
}

// The other writer knows nothing of the part that a write of this one left.
func TestOtherWriterStartsAfterAPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	failed, _ := openTest(t, path, 1000, 3)
	other, _ := openTest(t, path, 1000, 3)
	write(t, other, line("b", 1, 100))
	// What a full disk leaves of a line of failed.
	half := line("a", 1, 100)[:50]
	if _, err := failed.(*file).log.WriteString(half); err != nil {
		t.Fatal(err)
	}
	write(t, other, line("b", 2, 100))
	write(t, other, line("b", 3, 100))
	want := line("b", 1, 100) + half + "\n" + line("b", 2, 100) + line("b", 3, 100)
	if got := read(t, path); got != want {
		t.Errorf("app.log = %q, want %q", got, want)
	}
}

// On a full disk the part of a line stays at the end, and every line fails. Only
// the first one may wait to see whether the part is still being written.
func TestWaitsOnceForAPartialLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	w, errOut := openTest(t, path, 1000, 3)
	f := w.(*file)
	waits := 0
	f.sleep = func(time.Duration) { waits++ }
	// full writes lines that the file does not take, after a part of a line.
	full := func(part string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(part), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.current(); err != nil {
			t.Fatal(err)
		}
		readOnly, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		f.log.Close()
		f.log = readOnly
		for i := range 10 {
			wantFallback(t, w, errOut, line("a", i, 100))
		}
	}
	full(`{"writer"`)
	if waits != 1 {
		t.Errorf("waited %d times, want once", waits)
	}
	full(`{"writer":"b"`) // the file has grown
	if waits != 2 {
		t.Errorf("waited %d times after the file grew, want twice", waits)
	}
	// Another file that ends in the same place.
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	full(`{"writer":"c"`)
	if waits != 3 {
		t.Errorf("waited %d times after the file changed, want three times", waits)
	}
}
