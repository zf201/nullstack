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

func TestWrapsBetweenWords(t *testing.T) {
	for _, c := range []struct {
		text   string
		length int
		want   string
	}{
		{"one two three", 0, "one two three"},
		{"one two three", 7, "one two\nthree"},
		{"one two\nthree four", 8, "one two\nthree\nfour"},
		{"žžž two", 3, "žžž\ntwo"},
		{"a-very-long-word and more", 5, "a-very-long-word\nand\nmore"},
		{"a-very-long-word", 5, "a-very-long-word"},
	} {
		if got := wrap(c.text, c.length); got != c.want {
			t.Errorf("wrap(%q, %d) = %q, want %q", c.text, c.length, got, c.want)
		}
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
		"a warning": {entry(`"level":"WARN","msg":"slow"`), head + "! slow\n"},
		"an error with a stack": {
			entry(`"level":"ERROR","msg":"panic","error":"oh no","stack":"one\n\ttwo\n"`),
			head + "✗ panic error=\"oh no\"\n                 stack:\n                 one\n                 \ttwo\n",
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
	io.WriteString(l, "before\n--- mail ---\nTo: ana@example.com\n--- end of mail ---\nafter\n")
	for i, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if isMail := i > 0 && i < 4; strings.Contains(line, cyan) != isMail {
			t.Errorf("line %d = %q; want only the mail in its colour", i+1, line)
		}
	}
}

func TestOneCauseIsShownOnce(t *testing.T) {
	fails := func(text string) func(context.Context, io.Writer) error {
		return func(_ context.Context, w io.Writer) error {
			io.WriteString(w, text)
			return errors.New("exit status 1")
		}
	}
	var out bytes.Buffer
	failed := RunSteps(t.Context(), &out, []Step{
		{Name: "vet", Run: fails("# shop/a\nvet: a/a.go:7:2: undefined: x\n")},
		{Name: "lint", Run: fails("a/a.go:7:2: undefined: x (typecheck)\n")},
		{Name: "styles", Run: fails("a/b.go:1: : # shop/a\n\na/a.go\n  9:3  error  no\n")},
		{Name: "other", Run: fails("a/a.go:8:2: too long\n")},
		{Name: "test", Run: fails("./a/a.go:7:2: undefined: x\n--- FAIL: TestB (0.00s)\n")},
		{Name: "no place", Run: fails("no network\n")},
	})
	_, details, _ := strings.Cut(out.String(), "\n\n")
	if failed != 6 || !strings.Contains(details, "where the code above is wrong: lint, styles\n") || strings.Contains(details, "typecheck") || strings.Contains(details, "9:3") {
		t.Errorf("failed = %d, %s; want the line that is known only once", failed, out.String())
	}
	for _, want := range []string{"vet: a/a.go:7:2", "too long", "TestB", "no network"} {
		if !strings.Contains(details, want) {
			t.Errorf("lacks %q: %s", want, details)
		}
	}
}
