package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunSteps(t *testing.T) {
	var out bytes.Buffer
	failed, _ := RunSteps(t.Context(), &out, []Step{
		{Name: "good", Cmd: []string{"sh", "-c", "echo all is well"}, Fix: "null nothing"},
		{Name: "bad", Dir: t.TempDir(), Cmd: []string{"sh", "-c", "echo line one; echo line two >&2; exit 3"}, Fix: "null repair"},
	})
	if failed != 1 {
		t.Errorf("failed = %d, want 1", failed)
	}
	for _, want := range []string{"good", "bad", "line one\n", "line two\n", "null repair"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q: %s", want, out.String())
		}
	}
	for _, unwanted := range []string{"all is well\n", "null nothing", "\x1b"} {
		if strings.Contains(out.String(), unwanted) {
			t.Errorf("output has %q: %s", unwanted, out.String())
		}
	}
}

func TestRunStepsWithFunctions(t *testing.T) {
	var out bytes.Buffer
	failed, _ := RunSteps(t.Context(), &out, []Step{
		{Name: "unsure", Run: func(context.Context, io.Writer) error { return warning("could not look") }},
		{Name: "broken", Run: func(_ context.Context, w io.Writer) error {
			fmt.Fprintln(w, "found this")
			return errors.New("no good")
		}},
		{Name: "absent", Cmd: []string{"no-such-program"}},
	})
	if failed != 2 {
		t.Errorf("failed = %d, want 2: a warning is not a failure", failed)
	}
	for _, want := range []string{"could not look", "found this", "no good", "no-such-program"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q: %s", want, out.String())
		}
	}
}

func TestRunStepsLeavesNoProcessWhenStopped(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan int, 1)
	go func() {
		// The grandchild ignores the signal and would live on alone.
		failed, _ := RunSteps(ctx, io.Discard, []Step{{Name: "slow", Cmd: []string{
			"sh", "-c", `sh -c 'trap "" TERM; echo $$ > "` + pidFile + `"; while :; do sleep 0.1; done' & wait`,
		}}})
		done <- failed
	}()
	pid := waitForPID(t, pidFile)
	cancel()
	select {
	case failed := <-done:
		if failed != 1 {
			t.Errorf("failed = %d, want 1", failed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunSteps did not return")
	}
	waitUntilGone(t, pid)
}

func waitForPID(t *testing.T, path string) int {
	t.Helper()
	var pid int
	eventually(t, "a process to start", func() bool {
		content, _ := os.ReadFile(path)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(content)))
		return pid > 0
	})
	return pid
}

func waitUntilGone(t *testing.T, pid int) {
	t.Helper()
	eventually(t, "a process to end", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("gave up waiting for " + what)
		}
	}
}

func TestBrokenBuildLeavesOutWhatNeedsIt(t *testing.T) {
	for _, builds := range []bool{true, false} {
		var out bytes.Buffer
		ran := false
		failed, skipped := RunSteps(t.Context(), &out, []Step{
			{Name: goBuild, Run: func(context.Context, io.Writer) error {
				time.Sleep(50 * time.Millisecond) // the others must wait
				if builds {
					return nil
				}
				return errors.New("a.go:7: undefined: x")
			}},
			{Name: "styles", Run: func(context.Context, io.Writer) error { return errors.New("b.css is wrong") }},
			{Name: "go test", NeedsBuild: true, Run: func(context.Context, io.Writer) error { ran = true; return errors.New("--- FAIL") }},
		})
		if builds && (failed != 2 || skipped != 0 || !ran) {
			t.Errorf("failed = %d, skipped = %d, ran = %t; want all to run: %s", failed, skipped, ran, out.String())
		}
		if !builds && (failed != 2 || skipped != 1 || ran || !strings.Contains(out.String(), "– go test           needs a build\n") || !strings.Contains(out.String(), "undefined: x") || !strings.Contains(out.String(), "b.css is wrong")) {
			t.Errorf("failed = %d, skipped = %d, ran = %t; want go test left out: %s", failed, skipped, ran, out.String())
		}
	}
}

func TestPanicFailsOnlyItsStep(t *testing.T) {
	var out bytes.Buffer
	failed, _ := RunSteps(t.Context(), &out, []Step{
		{Name: "broken", Run: func(context.Context, io.Writer) error { panic("oh no") }},
		{Name: "good", Cmd: []string{"true"}},
	})
	if failed != 1 || !strings.Contains(out.String(), "oh no") || !strings.Contains(out.String(), "steps_test.go") || !strings.Contains(out.String(), "✓ good") {
		t.Errorf("failed = %d, %s; want the panic, where it was, and the other step", failed, out.String())
	}
}

func TestOneFileHasTheWholeOutput(t *testing.T) {
	var out strings.Builder
	RunSteps(t.Context(), &out, []Step{{Name: "long", Run: func(_ context.Context, w io.Writer) error {
		io.WriteString(w, "the output\n"+strings.Repeat("a\n", 100))
		return errors.New("the error\n" + strings.Repeat("b\n", 100))
	}}})
	_, file, _ := strings.Cut(out.String(), " lines: ")
	file, _, _ = strings.Cut(file, "\n")
	if whole := read(t, "/", file); strings.Count(out.String(), "shortened;") != 1 || !strings.Contains(whole, "the output") || !strings.Contains(whole, "the error") {
		t.Errorf("%s has %q, want the output and the error: %s", file, whole, out.String())
	}
}
