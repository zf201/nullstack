package text_test

import (
	"strings"
	"testing"

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/platform/text"
)

// accepts checks what is stored for each text.
func accepts(t *testing.T, read func(string) (string, error), cases map[string]string) {
	t.Helper()
	for s, want := range cases {
		if got, err := read(s); got != want || err != nil {
			t.Errorf("%.60q gives %.60q, %v; want %.60q", s, got, err, want)
		}
	}
}

func refuses(t *testing.T, read func(string) (string, error), cases ...string) {
	t.Helper()
	for _, s := range cases {
		_, err := read(s)
		if err == nil {
			t.Errorf("%.60q was accepted", s)
			continue
		}
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", "field")
	}
}

func TestLine(t *testing.T) {
	name := func(s string) (string, error) { return text.Line("field", s, 1, 10) }
	accepts(t, name, map[string]string{
		"  Ana Žagar ": "Ana Žagar", "Ana\n": "Ana", "🙂": "🙂", " " + strings.Repeat("š", 10): strings.Repeat("š", 10),
	})
	refuses(t, name, "", " \n ", strings.Repeat("š", 11),
		"a\x00b", "a\xffb", "a\uFFFDb", // unreadable
		"a\nb", "a\r\nb", "a\u2028b", "a\u2029b", "a\u0085b", "a\tb", "a\x1b[2J") // more than one line, or control characters

	optional := func(s string) (string, error) { return text.Line("field", s, 0, 10) }
	accepts(t, optional, map[string]string{"": "", "  ": "", "Ana": "Ana"})

	code := func(s string) (string, error) { return text.Line("field", s, 3, 3) }
	accepts(t, code, map[string]string{" EUR ": "EUR"})
	refuses(t, code, "", "EU", "EURO")
}

func TestLines(t *testing.T) {
	notes := func(s string) (string, error) { return text.Lines("field", s, 0, 10) }
	accepts(t, notes, map[string]string{"": "", " one\r\ntwo\n": "one\ntwo", "one\rtwo": "one\ntwo", "a\tb": "a\tb"})
	refuses(t, notes, strings.Repeat("š", 11), "a\x00b", "a\xffb", "a\uFFFDb", "a\x1b[2J", "a\u0085b")
}

func TestEmail(t *testing.T) {
	email := func(s string) (string, error) { return text.Email("field", s) }
	const domain = "@example.com"
	accepts(t, email, map[string]string{
		" Ana@Example.COM ": "ana@example.com", "ana+shop@mail.example.com": "ana+shop@mail.example.com", "žan@example.com": "žan@example.com",
		strings.Repeat("a", 242) + domain: strings.Repeat("a", 242) + domain,
	})
	refuses(t, email, "", " ", "ana", domain, "Ana <ana@example.com>", "<ana@example.com>",
		"ana@example.com, boris@example.com", "ana@example.com\r\nBcc: boris@example.com", "a\xffb@example.com",
		strings.Repeat("a", 243)+domain,
		"ana@localhost", "ana@[192.0.2.1]", "ana@example.", "ana@.com", "an\u200ba@example.com", "ana@exa\u202emple.com", `"a b"@example.com`)

	optional := func(s string) (string, error) { return text.OptionalEmail("field", s) }
	accepts(t, optional, map[string]string{" ": "", "Ana@example.com": "ana@example.com"})
	refuses(t, optional, "ana")
}
