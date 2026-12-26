package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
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

// visible shows what would steer a terminal, such as \x1b, instead of passing it
// on: the log has text of users. That includes what reverses the order of letters.
func visible(text string) string {
	var out strings.Builder
	for i, r := range text {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(text[i:], string(r)):
			fmt.Fprintf(&out, `\x%02x`, text[i])
		case unicode.IsControl(r) && r != '\t', r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			out.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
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

// logEntry is a line that slog wrote as JSON. Its values can have equal names.
type logEntry struct {
	at             time.Time
	level, message string
	values         []logValue
}

type logValue struct{ name, text string }

// readEntry takes only an object that starts as slog starts it.
func readEntry(line string) (e logEntry, ok bool) {
	if !strings.HasPrefix(line, "{") || !json.Valid([]byte(line)) {
		return e, false
	}
	parts := json.NewDecoder(strings.NewReader(line))
	_, _ = parts.Token() // {
	for parts.More() {
		name, _ := parts.Token()
		var raw json.RawMessage
		_ = parts.Decode(&raw)
		text := string(raw) // a number, null, a list and so on
		if raw[0] == '"' {
			_ = json.Unmarshal(raw, &text)
		}
		e.values = append(e.values, logValue{fmt.Sprint(name), text})
	}
	at, err := time.Parse(time.RFC3339Nano, e.take("time"))
	e.at, e.level, e.message = at, e.take("level"), e.take("msg")
	return e, err == nil && e.level != "" && e.message != ""
}

// take removes the first value of that name.
func (e *logEntry) take(name string) string {
	i := slices.IndexFunc(e.values, func(v logValue) bool { return v.name == name })
	if i < 0 {
		return ""
	}
	text := e.values[i].text
	e.values = slices.Delete(e.values, i, i+1)
	return text
}

var (
	simpleValue = regexp.MustCompile(`^[^\s"=]+$`)
	httpStatus  = regexp.MustCompile(`^\d{3}$`)
)

// write shows a request in columns, and other lines as their text and values. The ID of
// a request is only there if it failed: with it, one finds the other lines of the
// request.
func (e logEntry) write(w io.Writer) string {
	text := visible(e.message)
	isStatus := func(v logValue) bool { return v.name == "status" && httpStatus.MatchString(v.text) }
	switch {
	case e.message == "request" && slices.ContainsFunc(e.values, isStatus):
		i := slices.IndexFunc(e.values, isStatus) // which may not be the first of that name
		status := e.values[i].text
		e.values = slices.Delete(e.values, i, i+1)
		failed := status[0] == '5'
		if failed {
			status = paint(w, red, status)
		} else if status[0] == '4' {
			status = paint(w, amber, status)
		}
		method, route := visible(e.take("method")), visible(cmp.Or(e.take("route"), "(no such route)"))
		text = fmt.Sprintf("%-6s %-38s %s %s", method, route, status, paint(w, faint, fmt.Sprintf("%5s ms", visible(e.take("durationMs")))))
		if id := e.take("requestId"); failed {
			text += " " + paint(w, faint, " requestId="+visible(id))
		} else if len(e.values) > 0 {
			text += " "
		}
	case strings.HasPrefix(e.level, "DEBUG"):
		text = paint(w, faint, "debug "+text)
	case strings.HasPrefix(e.level, "WARN"):
		text = paint(w, amber, string(warn)+" "+text)
	case strings.HasPrefix(e.level, "ERROR"):
		text = paint(w, red, string(problem)+" "+text)
	}
	after := ""
	for _, v := range e.values {
		name, value := visible(v.name), v.text
		switch {
		case strings.Contains(value, "\n"): // such as a stack
			after += "\n" + paint(w, faint, name+":")
			for line := range strings.SplitSeq(strings.TrimSpace(value), "\n") {
				after += "\n" + visible(line)
			}
			continue
		case !simpleValue.MatchString(value) || visible(value) != value:
			value = strconv.Quote(value)
		}
		text += " " + paint(w, faint, name+"=") + value
	}
	return text + after
}
