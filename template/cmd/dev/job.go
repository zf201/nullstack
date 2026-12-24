package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

// jobRun passes on to the app, which knows the jobs. It builds the app itself,
// because "go run" adds a line about the exit code.
func jobRun(ctx context.Context, t *tool, args []string) error {
	if _, _, err := localDatabase(t.out); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "job-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, "app")
	if _, err := output(ctx, "", "go", "build", "-buildvcs=false", "-o", binary, "./cmd/app"); err != nil {
		return err
	}
	cmd := jobCommand(ctx, binary, args)
	cmd.Stdout, cmd.Stderr = t.out, t.err
	err = runCommand(cmd)
	if _, ended := errors.AsType[*exec.ExitError](err); ended {
		return errReported // the app has said why
	}
	return err
}

// jobCommand gives a job as long to stop as null dev does.
func jobCommand(ctx context.Context, binary string, args []string) *exec.Cmd {
	cmd := newCommand(ctx, "", append([]string{binary, "job", "run"}, args...)...)
	cmd.WaitDelay = stopGrace
	return cmd
}
