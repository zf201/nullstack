// How lines of the app's log look for people. The command null and every project have this
// same file, because they cannot import each other: change both, a test compares them.

package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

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

var someSpaces = regexp.MustCompile(`[ \t]{2,}`)

// shortSpaces counts long gaps instead of showing them, also of tabs. Where a terminal wraps,
// what comes after a gap could look like an entry of its own.
func shortSpaces(text string) string {
	return someSpaces.ReplaceAllStringFunc(text, func(gap string) string {
		if len(gap) < 4 && !strings.Contains(gap, "\t") {
			return gap
		}
		return fmt.Sprintf("<%d spaces>", len(gap))
	})
}

// furtherLine is one of several lines of a value. It keeps its indent, as in a stack, if that
// is not so long that it could wrap.
func furtherLine(line string) string {
	text := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(text)]
	if len(indent)+7*strings.Count(indent, "\t") > 32 { // a tab is up to 8 wide
		return oneLine(line)
	}
	return indent + oneLine(text)
}

func oneLine(text string) string { return shortSpaces(visible(text)) }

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
	text := oneLine(e.message)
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
		method, route := oneLine(e.take("method")), oneLine(cmp.Or(e.take("route"), "(no such route)"))
		text = fmt.Sprintf("%-6s %-38s %s %s", method, route, status, paint(w, faint, fmt.Sprintf("%5s ms", oneLine(e.take("durationMs")))))
		if id := e.take("requestId"); failed {
			text += " " + paint(w, faint, " requestId="+oneLine(id))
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
		name, value := oneLine(v.name), v.text
		switch {
		case strings.Contains(value, "\n"): // such as a stack
			// The mark tells them from the next entry: a visitor may have typed one.
			after += "\n" + paint(w, faint, "│ "+name+":")
			for line := range strings.SplitSeq(strings.TrimSpace(value), "\n") {
				after += "\n" + paint(w, faint, "│ ") + furtherLine(line)
			}
			continue
		case !simpleValue.MatchString(value) || visible(value) != value:
			value = strconv.Quote(value)
		}
		text += " " + paint(w, faint, name+"=") + shortSpaces(value)
	}
	return text + after
}
