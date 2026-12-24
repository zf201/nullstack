package text_test

import (
	"strings"
	"testing"

	"example.com/app/internal/platform/text"
)

func check(t *testing.T, name string, is func(string) bool, cases map[string]bool) {
	t.Helper()
	for s, want := range cases {
		if got := is(s); got != want {
			t.Errorf("%s(%.60q) = %t, want %t", name, s, got, want)
		}
	}
}

func TestReadable(t *testing.T) {
	check(t, "Readable", text.Readable, map[string]bool{
		"": true, "Ana Žagar": true, "two\nlines\t": true, "🙂": true,
		"a\x00b": false, "a\xffb": false, "a\uFFFDb": false,
	})
}

func TestSingleLine(t *testing.T) {
	check(t, "SingleLine", text.SingleLine, map[string]bool{
		"": true, "Ana Žagar": true, " a ": true,
		"Ana\nEmail: x@example.com": false, "Ana\r\nBcc: x@example.com": false, "Ana\u2028Novak": false, "Ana\u2029Novak": false,
		"Ana\u0085Novak": false, "Ana\tNovak": false, "Ana\x1b[2J": false,
	})
}

func TestEmailAddress(t *testing.T) {
	check(t, "EmailAddress", text.EmailAddress, map[string]bool{
		"ana@example.com": true, "ana+shop@mail.example.com": true, "žan@example.com": true,
		"": false, "ana": false, "@example.com": false, "Ana <ana@example.com>": false, "<ana@example.com>": false,
		" ana@example.com": false, "ana@example.com, boris@example.com": false, "ana@example.com\r\nBcc: boris@example.com": false,
		strings.Repeat("a", 300): false,
	})
}
