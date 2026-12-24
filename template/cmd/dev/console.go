package main

import (
	"bytes"
	"io"
	"os"
	"sync"
)

const (
	bold  = "\x1b[1m"
	red   = "\x1b[31m"
	green = "\x1b[32m"
	amber = "\x1b[33m"
	faint = "\x1b[2m"
	reset = "\x1b[0m"
)

// console is a standard output that several goroutines may use.
type console struct {
	w      io.Writer
	color  bool
	closed func() // called when nobody reads the output any more; may be nil

	mu sync.Mutex
}

func (c *console) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.w.Write(p)
	if err != nil && c.closed != nil {
		c.closed()
	}
	return n, err
}

// paint colours text if w is a console that shows colours.
func paint(w io.Writer, style, text string) string {
	if c, ok := w.(*console); ok && c.color {
		return style + text + reset
	}
	return text
}

// colorful follows https://no-color.org.
func colorful(f *os.File) bool {
	return isTerminal(f) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull) // also a device
	return err != nil || !os.SameFile(info, null)
}

// labelled returns a writer that puts name before every line.
func (c *console) labelled(name string) *labelled {
	return &labelled{console: c, label: paint(c, faint, name+" │") + " "}
}

type labelled struct {
	console *console
	label   string

	mu      sync.Mutex
	partial []byte
}

// Write passes on whole lines only, so that those of two programs do not mix.
func (l *labelled) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, p...)
	end := bytes.LastIndexByte(l.partial, '\n') + 1
	var lines []byte
	for line := range bytes.Lines(l.partial[:end]) {
		lines = append(append(lines, l.label...), line...)
	}
	l.partial = bytes.Clone(l.partial[end:])
	if len(lines) > 0 {
		if _, err := l.console.Write(lines); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// flush writes a last line that has no end.
func (l *labelled) flush() {
	l.mu.Lock()
	unfinished := len(l.partial) > 0
	l.mu.Unlock()
	if unfinished {
		_, _ = l.Write([]byte("\n"))
	}
}
