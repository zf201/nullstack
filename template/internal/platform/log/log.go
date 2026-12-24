// Package log builds the app's logger.
package log

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"regexp"
)

// email allows every character that may stand unquoted before the "@", which can
// also be URL-encoded. In a query it therefore takes in what precedes the
// address: hiding too much is better than showing a part of it.
var email = regexp.MustCompile("([\\p{L}\\p{N}.!#$%&'*+/=?^_`{|}~-]+)(@|%40)([\\p{L}\\p{N}.-]+\\.\\p{L}{2,})")

// New returns a JSON logger that masks email addresses in messages and values.
func New(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Value.Kind() {
			case slog.KindString:
				a.Value = slog.StringValue(MaskEmails(a.Value.String()))
			case slog.KindAny:
				a.Value = slog.AnyValue(maskAny(a.Value.Any()))
			}
			return a
		},
	}))
}

// MaskEmails keeps at most the first two characters before the "@", and never
// all of them.
func MaskEmails(s string) string {
	return email.ReplaceAllStringFunc(s, func(address string) string {
		parts := email.FindStringSubmatch(address)
		local := []rune(parts[1])
		return string(local[:min(2, len(local)-1)]) + "***" + parts[2] + parts[3]
	})
}

// maskAny handles errors, slices, maps and structs by masking the strings in
// their JSON form.
func maskAny(v any) any {
	if err, ok := v.(error); ok {
		return MaskEmails(err.Error())
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return "unloggable value"
	}
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber() // float64 would change large IDs
	if err := decoder.Decode(&decoded); err != nil {
		return "unloggable value"
	}
	return maskDecoded(decoded)
}

func maskDecoded(v any) any {
	switch v := v.(type) {
	case string:
		return MaskEmails(v)
	case []any:
		for i := range v {
			v[i] = maskDecoded(v[i])
		}
	case map[string]any:
		masked := make(map[string]any, len(v))
		for key, value := range v {
			masked[MaskEmails(key)] = maskDecoded(value)
		}
		return masked
	}
	return v
}
