// Package text checks what people type. A service uses it to say what is wrong
// with a field.
package text

import (
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Readable reports whether s is text that Postgres accepts. Check it before
// strings.ToLower and the like, which hide invalid UTF-8. U+FFFD, which
// ContainsRune also finds in place of invalid UTF-8, is refused because reading
// JSON has already put it where the text was broken.
func Readable(s string) bool {
	return !strings.ContainsRune(s, utf8.RuneError) && !strings.ContainsRune(s, 0)
}

// SingleLine reports whether s has no line breaks, tabs or other control
// characters. With those a name could pass for several lines, for example in a
// mail. Unicode counts two line breaks apart from the others.
func SingleLine(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) })
}

// EmailAddress reports whether s is one email address and nothing else, such as a
// name in front of it.
func EmailAddress(s string) bool {
	address, err := mail.ParseAddress(s)
	return err == nil && address.Address == s
}
