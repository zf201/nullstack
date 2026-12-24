package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/selfupdate"
)

func versionCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		return refuse(stderr, "version", args[0])
	}
	// An update reads the version from this line to check what it installed.
	fmt.Fprintf(stdout, "null %s (%s)\n", selfupdate.Current(), runtime.Version())
	return 0
}

// afterUpdate lets a test act once the update is done.
var afterUpdate = func() {}

func updateCommand(args []string, stdout, stderr io.Writer) int {
	checkOnly := len(args) > 0 && args[0] == "--check"
	if rest := args[min(1, len(args)):]; len(rest) > 0 || len(args) == 1 && !checkOnly {
		return refuse(stderr, "update", args[len(args)-1])
	}
	running, err := os.Executable()
	if err != nil {
		complain(stderr, err.Error())
		return 1
	}

	// A signal stops Go, and null ends once that is done.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 1)
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(s) {
			signal.Notify(signals, s)
		}
	}
	stopped := make(chan os.Signal, 1)
	go func() {
		select {
		case s := <-signals:
			stopped <- s
			cancel()
		case <-ctx.Done():
			stopped <- nil
		}
	}()
	done := during(stdout, "asking for the newest release")
	if c, ok := stdout.(*console); ok && c.person {
		stderr = stdout // one screen, on which only one of them can know the last line
	}
	err = selfupdate.Update(ctx, selfupdate.Toolchain{Stderr: stderr}, stdout, selfupdate.Current(), running, checkOnly)
	done()
	afterUpdate()
	signal.Stop(signals)
	cancel()
	s := <-stopped
	if s == nil {
		select {
		case s = <-signals:
		default:
		}
	}

	switch {
	// A signal that came too late to stop anything does not undo the result.
	case s != nil && err != nil:
		return 128 + int(s.(syscall.Signal)) // as a shell reports it
	case errors.Is(err, selfupdate.ErrNoGo):
		complain(stderr, updateNeedsGo().Error())
		return 1
	case err != nil:
		complain(stderr, err.Error())
		return 1
	}
	return 0
}

// updateNeedsGo is what other commands say without Go, as far as that fits
// outside a project.
func updateNeedsGo() error {
	if wd, err := os.Getwd(); err == nil {
		if root, err := project.Find(wd); err == nil {
			return goMissing(root)
		}
	}
	return errors.New("null update needs Go, which is not installed or not in PATH: https://go.dev/dl")
}
