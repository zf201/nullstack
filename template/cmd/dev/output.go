package main

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

// labelled returns a writer that puts name before every line. With pretty it lays
// out the lines of the app's log for people; what is no such line stays as it is.
func (c *console) labelled(name string, pretty bool) *labelled {
	return &labelled{console: c, name: name, pretty: pretty}
}

// labelled is the output of one program that null dev runs. The app and Vite write at
// the same time, each to its own.
type labelled struct {
	console *console
	name    string
	pretty  bool

	mu      sync.Mutex
	partial []byte
	last    string // the time that was shown last
	inMail  bool
}

// Write passes on whole lines only, so that those of two programs do not mix.
func (l *labelled) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, p...)
	end := bytes.LastIndexByte(l.partial, '\n') + 1
	var lines []byte
	for line := range bytes.Lines(l.partial[:end]) {
		text := strings.TrimSuffix(string(line), "\n")
		switch {
		case l.pretty:
			lines = append(lines, l.layOut(text)...)
		case l.console.person:
			lines = append(lines, l.name+" │ "+visible(text)+"\n"...)
		default:
			lines = append(append(lines, l.name+" │ "...), line...)
		}
	}
	l.partial = bytes.Clone(l.partial[end:])
	if len(lines) > 0 {
		if _, err := l.console.Write(lines); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// say writes a line of null dev itself, which may have colours.
func (l *labelled) say(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := l.name + " │ " + text + "\n"
	if l.pretty {
		line = l.lineAt(time.Now(), text)
	}
	_, _ = io.WriteString(l.console, line)
}

// flush writes a last line that has no end, of a program that has ended.
func (l *labelled) flush() {
	l.mu.Lock()
	unfinished := len(l.partial) > 0
	l.mu.Unlock()
	if unfinished {
		_, _ = l.Write([]byte("\n"))
	}
	l.mu.Lock()
	l.inMail = false
	l.mu.Unlock()
}

// layOut makes a line for people of one that the app or Vite has written.
func (l *labelled) layOut(line string) string {
	if l.name == "web" {
		line = terminalCodes.ReplaceAllString(line, "") // Vite has colours if FORCE_COLOR is set
		if viteBanner.MatchString(line) {
			return ""
		}
		line = viteTime.ReplaceAllString(line, "")
	}
	if entry, ok := readEntry(line); ok {
		return l.lineAt(entry.at, entry.write(l.console))
	}
	text := visible(line)
	// The mail of development is one block between these two lines.
	if l.inMail = l.inMail || line == "--- mail ---"; l.inMail && l.name == "api" {
		style := cyan
		if text != "" && !strings.Contains(text, " ") {
			style = bold + cyan // a code or a link, which somebody wants to copy
		}
		text = paint(l.console, style, text)
	}
	if line == "--- end of mail ---" {
		l.inMail = false
	}
	return l.lineAt(time.Now(), text)
}

// lineAt puts the time and the name before a text, but does not repeat the same
// time.
func (l *labelled) lineAt(at time.Time, text string) string {
	clock := at.Local().Format(time.TimeOnly)
	if clock == l.last {
		clock = strings.Repeat(" ", len(clock))
	} else {
		l.last = clock
	}
	margin := "\n" + strings.Repeat(" ", len(clock)+len("  api  "))
	return paint(l.console, faint, clock+"  "+l.name) + "  " + strings.ReplaceAll(text, "\n", margin) + "\n"
}

var (
	// viteBanner says what null dev has said itself.
	viteBanner = regexp.MustCompile(`^\s*(VITE v.* ready in .*|➜ .*)?$`)
	viteTime   = regexp.MustCompile(`^\d+:\d+:\d+( [AP]M)? \[vite\] (\((client|ssr)\) )?`)
)
