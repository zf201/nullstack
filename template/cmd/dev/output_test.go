package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestOnlyPeopleGetColours(t *testing.T) {
	terminal, err := os.Open("/dev/ptmx")
	if err != nil {
		t.Skip("there is no terminal here")
	}
	defer terminal.Close()
	for _, name := range []string{"CI", "NO_COLOR", "TERM"} {
		t.Setenv(name, "")
	}
	for _, c := range []struct {
		name, value   string
		person, color bool
	}{
		{"TERM", "xterm", true, true},
		{"NO_COLOR", "1", true, false},
		{"TERM", "dumb", false, false},
		{"CI", "true", false, false},
	} {
		t.Run(c.name+"="+c.value, func(t *testing.T) {
			t.Setenv(c.name, c.value)
			if got := newConsole(terminal, nil); got.person != c.person || got.color != c.color {
				t.Errorf("person = %t, colour = %t; want %t and %t", got.person, got.color, c.person, c.color)
			}
		})
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if got := newConsole(null, nil); got.person || got.color {
		t.Error("the null device counts as a terminal")
	}
}

func TestStatusStaysBelowTheOutput(t *testing.T) {
	var out bytes.Buffer
	c := &console{w: &out, person: true}
	c.setStatus("working")
	io.WriteString(c, "one\n\ntwo")
	io.WriteString(c, " and a half\n")
	c.setStatus("")
	const status, clear = "\x1b[?7l  working\x1b[?7h", "\r\x1b[K"
	if want := status + clear + "  one\n\n  two" + " and a half\n" + status + clear; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}

	out.Reset()
	plain := &console{w: &out}
	done := during(plain, "working")
	io.WriteString(plain, "one\n")
	complain(plain, "it is\nbroken")
	done()
	if want := "one\nit is\nbroken\n"; out.String() != want {
		t.Errorf("without a terminal = %q, want %q", out.String(), want)
	}
}

func TestHelpFitsATerminal(t *testing.T) {
	var out bytes.Buffer
	c := &console{w: &out, person: true}
	overview(c, entries(commands))
	for _, command := range commands {
		writeHelp(c, "null "+command.name+" "+command.takes, command.summary, command.help)
	}
	for line := range strings.Lines(out.String()) {
		if n := utf8.RuneCountInString(line) - 1; n > 80 {
			t.Errorf("%d characters are too many: %s", n, line)
		}
	}
	for _, args := range [][]string{{"gem"}, {"udpate"}, {"db", "sead"}} {
		if code, _, stderr := runIn(t, t.TempDir(), args...); code != 2 || !strings.Contains(stderr, "did you mean null ") {
			t.Errorf("run(%q) = %d, %q; want the command that was meant", args, code, stderr)
		}
	}
}

func TestLogForPeople(t *testing.T) {
	at := time.Date(2026, 12, 24, 19, 47, 31, 0, time.Local).Format(time.RFC3339Nano)
	entry := func(rest string) string { return `{"time":"` + at + `",` + rest + "}\n" }
	const head, more = "  19:47:31  api  ", "            api  "
	for name, c := range map[string]struct{ line, want string }{
		"a request": {
			entry(`"level":"INFO","msg":"request","requestId":"x","method":"GET","route":"/api/customers","status":200,"durationMs":2`),
			head + "GET    /api/customers                         200     2 ms\n",
		},
		"a failed request": {
			entry(`"level":"INFO","msg":"request","requestId":"x","method":"PUT","route":"/api/customers/{id}","status":500,"durationMs":12`),
			head + "PUT    /api/customers/{id}                    500    12 ms  requestId=x\n",
		},
		"values in their order": {
			entry(`"level":"INFO","msg":"listening","z":"two words","a":1.50,"b":{"c":[1]},"d":""`),
			head + `listening z="two words" a=1.50 b="{\"c\":[1]}" d=""` + "\n",
		},
		"a request with more": {
			entry(`"level":"INFO","msg":"request","method":"GET","route":"/","status":200,"durationMs":2,"user":"ana","status":"odd"`),
			head + "GET    /                                      200     2 ms  user=ana status=odd\n",
		},
		"a status twice": {
			entry(`"level":"INFO","msg":"request","status":"","status":200,"method":"GET","route":"/","durationMs":2`),
			head + "GET    /                                      200     2 ms  status=\"\"\n",
		},
		"another status twice": {
			entry(`"level":"INFO","msg":"request","status":"abc","status":200,"method":"GET","route":"/","durationMs":2`),
			head + "GET    /                                      200     2 ms  status=abc\n",
		},
		"equal names and null": {entry(`"level":"INFO","msg":"hi","a":1,"a":2,"msg":"mine","b":null`), head + "hi a=1 a=2 msg=mine b=null\n"},
		"many spaces": {
			entry(`"level":"INFO","msg":"a      b","x":"c     17:00:02"`),
			head + `a<6 spaces>b x="c<5 spaces>17:00:02"` + "\n",
		},
		"many spaces in further lines": {
			entry(`"level":"INFO","msg":"hi","x":"a\n    b     17:00:02\n\t\tc\t\td  e\n` + strings.Repeat(" ", 40) + `17:00:03"`),
			head + "hi\n                 │ x:\n                 │ a\n                 │     b<5 spaces>17:00:02\n" +
				"                 │ \t\tc<2 spaces>d  e\n                 │ <40 spaces>17:00:03\n",
		},
		"a detail":  {entry(`"level":"DEBUG","msg":"cache"`), head + "debug cache\n"},
		"a warning": {entry(`"level":"WARN","msg":"slow"`), head + "! slow\n"},
		"an error with a stack": {
			entry(`"level":"ERROR","msg":"panic","error":"oh no","stack":"one\n\ttwo\n"`),
			head + "✗ panic error=\"oh no\"\n                 │ stack:\n                 │ one\n                 │ \ttwo\n",
		},
	} {
		var out bytes.Buffer
		l := (&console{w: &out, person: true}).labelled("api", true)
		io.WriteString(l, c.line)
		if out.String() != c.want {
			t.Errorf("%s =\n%q, want\n%q", name, out.String(), c.want)
		}
		l = (&console{w: &out}).labelled("api", false)
		if out.Reset(); true {
			io.WriteString(l, c.line)
		}
		if out.String() != "api │ "+c.line {
			t.Errorf("%s in a pipe = %q, want it as it was", name, out.String())
		}
	}

	var out bytes.Buffer
	l := (&console{w: &out, person: true}).labelled("api", true)
	io.WriteString(l, entry(`"level":"INFO","msg":"one"`)+entry(`"level":"INFO","msg":"two"`))
	if want := head + "one\n" + more + "two\n"; out.String() != want {
		t.Errorf("the same second = %q, want %q", out.String(), want)
	}
	// Whatever is no line of the log stays.
	out.Reset()
	lines := []string{"plain  text ", "{not json}", `{"msg":"x"}`, `{"time":"yesterday","level":"INFO","msg":"x"}`, "", "--- mail ---", "To: ana@example.com", "", "--- end of mail ---", `[1, 2]`, "null"}
	io.WriteString(l, strings.Join(lines, "\n")+"\n")
	got := strings.Split(out.String(), "\n")
	for i, line := range lines {
		if text := regexp.MustCompile(`^  [\d: ]{8}  api  `).ReplaceAllString(got[i], ""); text != line {
			t.Errorf("line = %q, want %q", text, line)
		}
	}
}

func TestMailStandsOut(t *testing.T) {
	var out bytes.Buffer
	l := (&console{w: &out, person: true, color: true}).labelled("api", true)
	io.WriteString(l, "ABCD-1234\n--- end of mail ---\nbefore\n--- mail ---\nTo: ana@example.com\nABCD-1234\n--- end of mail ---\nafter\n")
	for i, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if isMail := i > 2 && i < 7; strings.Contains(line, cyan) != isMail {
			t.Errorf("line %d = %q; want only the mail in its colour", i+1, line)
		}
		if isCode := i == 5; strings.Contains(line, bold) != isCode {
			t.Errorf("line %d = %q; want only the code in bold", i+1, line)
		}
	}
}

func TestEveryFailureIsShown(t *testing.T) {
	fails := func(text, fix string) func(context.Context, io.Writer) error {
		return func(_ context.Context, w io.Writer) error {
			io.WriteString(w, text)
			return fixable{errors.New("exit status 1"), fix}
		}
	}
	var out bytes.Buffer
	RunSteps(t.Context(), &out, []Step{
		{Name: "web types", Run: fails("src/a.tsx(9,3): error TS1: no\n", "")},
		{Name: "web lint", Run: fails("src/a.tsx\n  4:3  error  unsafe\n", "")},
		{Name: "gofmt", Run: fails("a/a.go\n", "gofmt -w a/a.go")},
		{Name: "go vet", Run: fails("a/a.go:7:2: undefined: x\n", "")},
	})
	for _, want := range []string{"9,3", "4:3  error  unsafe", "fix: gofmt -w a/a.go", "a/a.go:7:2"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lacks %q: %s", want, out.String())
		}
	}
}

// Whatever a line has, it must not end null dev.
func FuzzLog(f *testing.F) {
	const head = `{"time":"2026-12-24T19:47:31Z","level":"INFO","msg":"request"`
	for _, line := range []string{
		"", "{", "{}", "null", "--- mail ---", "\xff\n\n", head + "}", head + `,"status":null}`, head + `,"status":[200],"status":{}}`,
		head + `,"status":"","status":200}`, head + `,"":"","status":"99","time":""}`, head + `,"a":"\n","b":"\ud800"}`, head + `,"status":200}{}`,
	} {
		f.Add(line)
	}
	f.Fuzz(func(t *testing.T, line string) {
		for _, name := range []string{"api", "web"} {
			l := (&console{w: io.Discard, person: true, color: true}).labelled(name, true)
			if _, err := io.WriteString(l, line+"\n"); err != nil {
				t.Error(err)
			}
			l.flush()
		}
	})
}

// What users write reaches the log, and must not steer the terminal.
func TestLogCannotSteerTheTerminal(t *testing.T) {
	head := `{"time":"2026-12-24T19:47:31Z","level":"INFO",`
	const evil = `\u001b[2J\r\n\u009b1m\u202e\u2066\u007f\u0007`
	for _, line := range []string{
		head + `"msg":"` + evil + `","value":"` + evil + `","` + evil + `":"simple` + `\u001b` + `","stack":"one\n` + evil + `"}`,
		head + `"msg":"request","method":"` + evil + `","route":"` + evil + `","status":500,"requestId":"` + evil + `","other":"` + evil + `"}`,
		"plain \x1b]0;title\x07 \r \u202a \u2069 \u009b \x9b",
		"--- mail ---",
		"Name: \x1b[31mAna\x1b[0m",
	} {
		for _, pretty := range []bool{true, false} {
			var out bytes.Buffer
			io.WriteString((&console{w: &out, person: true}).labelled("api", pretty), line+"\n")
			if found := regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x{9f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`).FindString(out.String()); found != "" || !utf8.Valid(out.Bytes()) {
				t.Errorf("%q, pretty %t = %q, which has %q", line, pretty, out.String(), found)
			}
		}
	}
	var out bytes.Buffer
	io.WriteString((&console{w: &out, person: true}).labelled("api", true), "a\tč \x1b[2J \u202e\n")
	if want := "a\tč \\x1b[2J \\u202e\n"; !strings.HasSuffix(out.String(), want) {
		t.Errorf("line = %q, want it to end with %q", out.String(), want)
	}
	// Whoever reads a pipe gets what the app wrote.
	out.Reset()
	io.WriteString((&console{w: &out}).labelled("api", false), "a \x1b[2J\n")
	if want := "api │ a \x1b[2J\n"; out.String() != want {
		t.Errorf("in a pipe = %q, want %q", out.String(), want)
	}
}
