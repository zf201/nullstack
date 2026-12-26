// Package ptytest runs a program at a terminal of its own, for tests of what null asks a
// person.
package ptytest

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Session is a program at a terminal.
type Session struct {
	t      testing.TB
	cmd    *exec.Cmd
	master *os.File
	ended  chan struct{} // closed once the program has ended and its output was read

	mu   sync.Mutex
	out  strings.Builder
	seen int // up to where Expect has looked
}

// Start starts cmd as the leader of a new session at a new terminal, which becomes its
// input and output where cmd has none yet. It is killed at the end of the test.
func Start(t testing.TB, cmd *exec.Cmd) *Session {
	t.Helper()
	master, name, err := open()
	if err != nil {
		t.Fatal("no terminal: ", err)
	}
	slave, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The child needs it as one of its files to make it its terminal.
	cmd.ExtraFiles = append(cmd.ExtraFiles, slave)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 2 + len(cmd.ExtraFiles)}
	if cmd.Stdin == nil {
		cmd.Stdin = slave
	}
	if cmd.Stdout == nil {
		cmd.Stdout = slave
	}
	if cmd.Stderr == nil {
		cmd.Stderr = slave
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &Session{t: t, cmd: cmd, master: master, ended: make(chan struct{})}
	read := make(chan struct{})
	go func() {
		defer close(read)
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			s.mu.Lock()
			s.out.Write(b[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		// macOS drops what was not read yet when the last one closes the terminal.
		time.Sleep(100 * time.Millisecond)
		slave.Close()
		select {
		case <-read:
		case <-time.After(time.Second): // something in the background still has the terminal
		}
		close(s.ended)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-s.ended
		master.Close()
	})
	return s
}

// Output is all that the program has written, with \n at the end of a line.
func (s *Session) Output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.ReplaceAll(s.out.String(), "\r\n", "\n")
}

// Expect waits until the program has written text, after what earlier calls have found.
func (s *Session) Expect(text string) {
	s.t.Helper()
	ended := false
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		out := s.Output()
		if at := strings.Index(out[s.seen:], text); at >= 0 {
			s.seen += at + len(text)
			return
		}
		if ended || time.Now().After(deadline) {
			s.t.Fatalf("no %q in the rest of the output (the program has ended: %t):\n%s\n---- all ----\n%s", text, ended, out[s.seen:], out)
		}
		select {
		case <-s.ended:
			ended = true // look once more
		default:
		}
	}
}

// Type types a line.
func (s *Session) Type(line string) {
	s.t.Helper()
	s.Press(line + "\n")
}

// Press presses keys, such as \x03 for Ctrl+C.
func (s *Session) Press(keys string) {
	s.t.Helper()
	if _, err := s.master.WriteString(keys); err != nil {
		s.t.Fatal(err)
	}
}

// Answer waits for a question and types the answer.
func (s *Session) Answer(question, answer string) {
	s.t.Helper()
	s.Expect(question)
	s.Type(answer)
}

// End waits for the end and returns the exit code.
func (s *Session) End() int {
	s.t.Helper()
	select {
	case <-s.ended:
	case <-time.After(90 * time.Second):
		s.t.Fatalf("the program does not end:\n%s", s.Output())
	}
	return s.cmd.ProcessState.ExitCode()
}
