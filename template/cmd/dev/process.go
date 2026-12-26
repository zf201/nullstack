package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// newCommand prepares a program with a process group of its own, so that the
// programs it starts can be stopped with it.
func newCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return signalGroup(cmd, syscall.SIGTERM) }
	// How long it may take to stop, and how long others may keep its output open.
	cmd.WaitDelay = time.Second
	return cmd
}

// signalGroup also reaches the programs that this one has started.
func signalGroup(cmd *exec.Cmd, s syscall.Signal) error {
	return syscall.Kill(-cmd.Process.Pid, s)
}

// runCommand runs cmd to its end, and leaves none of its processes behind.
func runCommand(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	err := cmd.Wait()
	_ = signalGroup(cmd, syscall.SIGKILL)
	return err
}

// output returns what a program prints. The error includes all of its output.
func output(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := newCommand(ctx, dir, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := runCommand(cmd); err != nil {
		return nil, fmt.Errorf("%s%s%s: %w", endLine(stdout.String()), endLine(stderr.String()), strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

func endLine(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// process is a program that runs until it is stopped.
type process struct {
	cmd  *exec.Cmd
	done chan struct{} // closed when it has ended
	err  error         // why it ended, once done is closed
}

// start runs a program and writes all of its output to out.
func start(out io.Writer, args ...string) (*process, error) {
	return startIn("", out, args...)
}

// startIn takes no context: null dev stops its programs itself, one after the other.
func startIn(dir string, out io.Writer, args ...string) (*process, error) {
	cmd := newCommand(context.Background(), dir, args...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd: cmd, done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		_ = signalGroup(cmd, syscall.SIGKILL) // what it left behind
		close(p.done)
	}()
	return p, nil
}

// stop asks the program to end, and kills it after the grace period or when now
// is closed.
func (p *process) stop(grace time.Duration, now <-chan struct{}) {
	if p.ended() {
		return
	}
	_ = signalGroup(p.cmd, syscall.SIGTERM)
	select {
	case <-p.done:
		return
	case <-now:
	case <-time.After(grace):
	}
	_ = signalGroup(p.cmd, syscall.SIGKILL)
	<-p.done
}

func (p *process) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}
