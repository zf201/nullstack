package log

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestMaskEmails(t *testing.T) {
	cases := map[string]string{
		"to ana.novak@example.com ok":     "to an***@example.com ok",
		"<bo@example.com>, x@example.com": "<b***@example.com>, ***@example.com",
		"no address @ here":               "no address @ here",
		"ana%40example.com":               "an***%40example.com",
		"?a=1&to=ana%40example.com&b=2":   "?a***%40example.com&b=2",
		"ana&co@example.com":              "an***@example.com",
		"ana=co@example.com":              "an***@example.com",
		"ana/co@example.com":              "an***@example.com",
		"ana!co@example.com":              "an***@example.com",
		"ana#co@example.com":              "an***@example.com",
	}
	for in, want := range cases {
		if got := MaskEmails(in); got != want {
			t.Errorf("MaskEmails(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLogMasksEveryValue(t *testing.T) {
	var out bytes.Buffer
	New(&out).With("with", "ana@example.com").Info("hello ana@example.com",
		"error", errors.New("no user ana@example.com"),
		"list", []string{"<ana@example.com>"},
		slog.Group("group", "to", "ana@example.com"),
		"count", 3,
	)

	line := out.String()
	if strings.Contains(line, "ana@example.com") {
		t.Errorf("address not masked: %s", line)
	}
	if got := strings.Count(line, "an***@example.com"); got != 5 {
		t.Errorf("masked addresses = %d, want 5: %s", got, line)
	}
	var entry map[string]any
	if err := json.Unmarshal(out.Bytes(), &entry); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if entry["count"] != float64(3) {
		t.Errorf("count = %v, want 3", entry["count"])
	}
}

func TestLogEscapesLineBreaks(t *testing.T) {
	var out bytes.Buffer
	New(&out).Info("request", "path", "/a\n{\"level\":\"ERROR\"}")
	if got := strings.Count(out.String(), "\n"); got != 1 {
		t.Errorf("lines = %d, want 1: %q", got, out.String())
	}
}

func TestLogKeepsLargeNumbersExact(t *testing.T) {
	var out bytes.Buffer
	New(&out).Info("row", "row", struct{ ID int64 }{9007199254740993})
	if !strings.Contains(out.String(), `"ID":9007199254740993`) {
		t.Errorf("number changed: %s", out.String())
	}
}
