package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// labelled returns a writer that puts name before every line. With pretty it lays
// out the lines of the app's log for people; what is no such line stays as it is.
func (c *console) labelled(name string, pretty bool) *labelled {
	return &labelled{console: c, name: name, pretty: pretty}
}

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
		if l.pretty {
			lines = append(lines, l.layOut(strings.TrimSuffix(string(line), "\n"))...)
		} else {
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

// flush writes a last line that has no end.
func (l *labelled) flush() {
	l.mu.Lock()
	unfinished := len(l.partial) > 0
	l.mu.Unlock()
	if unfinished {
		_, _ = l.Write([]byte("\n"))
	}
}

// layOut puts the time and the name before the text of a line, but does not
// repeat the same time.
func (l *labelled) layOut(line string) string {
	if l.name == "web" {
		if viteBanner.MatchString(line) {
			return ""
		}
		line = viteTime.ReplaceAllString(line, "")
	}
	at, text := time.Now(), line
	if entry, ok := readEntry(line); ok {
		at, text = entry.at, entry.write(l.console)
	} else if l.name == "api" {
		// The mail of development is one block between two such lines.
		border := strings.HasPrefix(line, "--- ") && strings.HasSuffix(line, "mail ---")
		if l.inMail = l.inMail != border; border || l.inMail {
			text = paint(l.console, cyan, line)
		}
	}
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

// logEntry is a line that slog wrote as JSON.
type logEntry struct {
	at             time.Time
	level, message string
	names          []string // of the values, in their order
	values         map[string]string
}

// readEntry takes only an object with the three values that slog always writes.
func readEntry(line string) (e logEntry, ok bool) {
	if !strings.HasPrefix(line, "{") {
		return e, false
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &raw) != nil {
		return e, false
	}
	e.values = map[string]string{}
	for name, value := range raw {
		var text string
		if json.Unmarshal(value, &text) != nil {
			text = string(value) // a number, a list and so on
		}
		e.values[name] = text
	}
	at, err := time.Parse(time.RFC3339Nano, e.values["time"])
	e.at, e.level, e.message = at, e.values["level"], e.values["msg"]
	if err != nil || e.level == "" || e.message == "" {
		return e, false
	}
	order := json.NewDecoder(strings.NewReader(line))
	_, _ = order.Token() // {
	for order.More() {
		name, _ := order.Token()
		var skipped json.RawMessage
		_ = order.Decode(&skipped)
		if name := fmt.Sprint(name); !slices.Contains([]string{"time", "level", "msg"}, name) {
			e.names = append(e.names, name)
		}
	}
	return e, true
}

var simpleValue = regexp.MustCompile(`^[^\s"=]+$`)

func (e logEntry) write(w io.Writer) string {
	if status := e.values["status"]; e.message == "request" && len(status) == 3 {
		style := map[byte]string{'4': amber, '5': red}[status[0]]
		if style != "" {
			status = paint(w, style, status)
		}
		text := fmt.Sprintf("%-6s %-38s %s %s", e.values["method"], cmp.Or(e.values["route"], "(no such route)"), status, paint(w, faint, fmt.Sprintf("%5s ms", e.values["durationMs"])))
		if style == red {
			text += paint(w, faint, "  requestId="+e.values["requestId"])
		}
		return text
	}
	text, after := e.message, ""
	switch {
	case e.level == "WARN":
		text = paint(w, amber, string(warn)+" "+text)
	case strings.HasPrefix(e.level, "ERROR"):
		text = paint(w, red, string(problem)+" "+text)
	}
	for _, name := range e.names {
		value := e.values[name]
		switch {
		case strings.Contains(value, "\n"): // such as a stack
			after += "\n" + paint(w, faint, name+":") + "\n" + strings.TrimSpace(value)
		case simpleValue.MatchString(value):
			text += " " + paint(w, faint, name+"=") + value
		default:
			text += " " + paint(w, faint, name+"=") + fmt.Sprintf("%q", value)
		}
	}
	return text + after
}
