package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// A signal reaches null in two ways. Ctrl+C in a terminal, or closing it, signals
// all of null's process group, so the command has it already, and passing it on
// would deliver it twice. A signal sent to null alone must be passed on. null
// cannot tell the two apart, so a second process of null, the witness, waits in
// the same group: what it gets too was meant for the group.

var stopSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

const witnessVariable = "NULL_SIGNAL_WITNESS"

// witness reports on its output each signal it gets, and ends when its input
// does, which is when null is gone.
func witness() {
	signals := make(chan os.Signal, 8)
	for _, s := range stopSignals {
		if !signal.Ignored(s) {
			signal.Notify(signals, s)
		}
	}
	go func() {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	os.Stdout.Write([]byte{0}) // ready
	for s := range signals {
		os.Stdout.Write([]byte{byte(s.(syscall.Signal))})
	}
}

type seen struct {
	signal syscall.Signal
	at     time.Time
}

// startWitness returns what the witness reports. The channel is closed if there
// is no witness, and then every signal is passed on.
func startWitness() (reports <-chan seen, stop func()) {
	found := make(chan seen, 8)
	none := func() (<-chan seen, func()) {
		close(found)
		return found, func() {}
	}
	self, err := os.Executable()
	if err != nil {
		return none()
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), witnessVariable+"=1")
	input, errIn := cmd.StdinPipe()
	output, errOut := cmd.StdoutPipe()
	if errors.Join(errIn, errOut) != nil || cmd.Start() != nil {
		return none()
	}
	stop = func() {
		input.Close()
		cmd.Wait()
	}
	b := make([]byte, 1)
	if _, err := io.ReadFull(output, b); err != nil {
		stop()
		return none()
	}
	go func() {
		defer close(found)
		for {
			if _, err := io.ReadFull(output, b); err != nil {
				return
			}
			found <- seen{syscall.Signal(b[0]), time.Now()}
		}
	}()
	return found, stop
}

// sentToGroup says whether the witness got s too. It may hear of it a moment
// after null does.
func sentToGroup(s syscall.Signal, reports <-chan seen) bool {
	for late := time.After(100 * time.Millisecond); ; {
		select {
		case r, ok := <-reports:
			if !ok {
				return false
			}
			if r.signal == s && time.Since(r.at) < time.Second {
				return true
			}
		case <-late:
			return false
		}
	}
}

// execute runs the built command in dir with null's input, output and terminal,
// and waits for it to end.
func execute(binary, dir string, args []string, signals <-chan os.Signal) (code int, err error) {
	reports, stop := startWitness()
	defer stop()
	// A signal that came in the meantime ends null before anything runs.
	select {
	case s := <-signals:
		return signalled(s.(syscall.Signal)), nil
	default:
	}

	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case s := <-signals:
			if !sentToGroup(s.(syscall.Signal), reports) {
				cmd.Process.Signal(s)
			}
		case err := <-done:
			if cmd.ProcessState == nil {
				return 0, err
			}
			if status := cmd.ProcessState.Sys().(syscall.WaitStatus); status.Signaled() {
				return signalled(status.Signal()), nil
			}
			return cmd.ProcessState.ExitCode(), nil
		}
	}
}
