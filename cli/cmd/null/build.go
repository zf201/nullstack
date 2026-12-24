package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

// build builds the project's cmd/dev into the cache folder and returns the
// binary. Unlike "go run", running that binary keeps the exit code, and gets the
// signals that are sent to it. If a signal arrives, build stops and returns it.
func build(root string, signals <-chan os.Signal) (binary string, stopped os.Signal, err error) {
	if _, err := exec.LookPath("go"); err != nil {
		return "", nil, goMissing(root)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", nil, err
	}
	// One folder for each project, named so that a person can tell which is which.
	sum := sha256.Sum256([]byte(root))
	dir := filepath.Join(cache, "nullstack", "dev", fmt.Sprintf("%s-%x", filepath.Base(root), sum[:8]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	// Each call builds in a folder of its own, so that calls do not disturb each
	// other.
	work, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(work)

	binary, next := filepath.Join(dir, "dev"), filepath.Join(work, "dev")
	// Go leaves a file alone that is already what it would build, so starting
	// from the last build saves linking it again.
	last, err := os.ReadFile(binary)
	if err == nil {
		err = os.WriteFile(next, last, 0o700)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Without the state of git, a commit is no change of the commands.
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", next, "./cmd/dev")
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr // standard output is the command's
	// Interrupted, Go removes its own work folder before it ends.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return "", nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case stopped = <-signals:
		cancel()
		<-done
		return "", stopped, nil
	case err := <-done:
		// Go can end by the same signal before null has seen it.
		select {
		case stopped = <-signals:
			return "", stopped, nil
		default:
		}
		if err != nil {
			return "", nil, err
		}
	}

	built, err := os.ReadFile(next)
	if err != nil {
		return "", nil, err
	}
	// The same file is kept, because macOS checks a new one when it first runs.
	// A change replaces it in one step, and what runs the old one keeps it.
	if bytes.Equal(built, last) {
		return binary, nil, nil
	}
	return binary, nil, os.Rename(next, binary)
}

// goMissing names the version of Go that the project needs.
func goMissing(root string) error {
	version := ""
	if mod, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		if found := regexp.MustCompile(`(?m)^go (\S+)`).FindSubmatch(mod); found != nil {
			version = " " + string(found[1])
		}
	}
	return fmt.Errorf("this project needs Go%s, which is not installed or not in PATH: https://go.dev/dl", version)
}
