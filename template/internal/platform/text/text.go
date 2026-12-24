// Package text checks what people type into the fields of a form, and returns it
// as it is stored. A wrong value gives an apperr.Invalid that names the field.
package text

import (
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"example.com/app/internal/platform/apperr"
)

// Line returns the text of a field with one line, without the spaces around it. It
// must have from minLength to maxLength characters, as in the field's tags and in
// the table; with a minLength of 0 it may be empty.
func Line(field, s string, minLength, maxLength int) (string, error) {
	s, err := check(field, s, minLength, maxLength)
	// A name with line breaks could pass for several lines, for example in a mail.
	// Unicode counts two line breaks apart from the other control characters.
	if err == nil && strings.ContainsFunc(s, func(r rune) bool { return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) }) {
		err = apperr.Invalid(field, "must not contain line breaks or other control characters")
	}
	return s, err
}

// Lines is Line for a field that may have several lines, such as notes. Every line
// break becomes \n, and tabs are allowed.
func Lines(field, s string, minLength, maxLength int) (string, error) {
	s, err := check(field, strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s), minLength, maxLength)
	if err == nil && strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		err = apperr.Invalid(field, "must not contain control characters")
	}
	return s, err
}

// Email returns an email address in lower case. It must be the address alone, without
// a name in front of it, at a domain with a dot, and without characters that nobody sees.
func Email(field, s string) (string, error) {
	s, err := Line(field, s, 1, 254)
	if err != nil {
		return s, err
	}
	address, err := mail.ParseAddress(s)
	_, domain, _ := strings.Cut(s, "@")
	name, end, hasDot := strings.Cut(domain, ".")
	if err != nil || address.Address != s || !hasDot || name == "" || end == "" || strings.HasSuffix(end, ".") ||
		strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Cf, r) || strings.ContainsRune(`[]" `, r) }) {
		return s, apperr.Invalid(field, "is not an email address")
	}
	return strings.ToLower(s), nil
}

// OptionalEmail is Email for a field that may be empty.
func OptionalEmail(field, s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	return Email(field, s)
}

func check(field, s string, minLength, maxLength int) (string, error) {
	// Postgres accepts neither invalid UTF-8 nor NUL. ContainsRune finds invalid
	// UTF-8 as U+FFFD, which reading JSON has already put where the text was broken.
	if strings.ContainsRune(s, utf8.RuneError) || strings.ContainsRune(s, 0) {
		return s, apperr.Invalid(field, "contains unreadable characters")
	}
	s = strings.TrimSpace(s)
	switch n := utf8.RuneCountInString(s); {
	case n == 0 && minLength > 0:
		return s, apperr.Invalid(field, "must not be blank")
	case n < minLength:
		return s, apperr.Invalid(field, fmt.Sprintf("must have at least %d characters", minLength))
	case n > maxLength:
		return s, apperr.Invalid(field, fmt.Sprintf("must have at most %d characters", maxLength))
	}
	return s, nil
}
