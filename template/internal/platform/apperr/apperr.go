// Package apperr holds the errors a service returns on purpose. Any other error
// is unexpected: it is logged, and the caller only learns that something failed.
package apperr

import "time"

// Kind says what went wrong, without tying services to HTTP.
type Kind int

const (
	KindNotFound Kind = iota + 1 // httpx answers with 404
	KindConflict                 // 409
	KindInvalid                  // 422
	KindTooMany                  // 429
)

// Error is safe to show to the caller, all of it.
type Error struct {
	Kind    Kind
	Code    string        // snake_case, for programs
	Message string        // for people
	Field   string        // JSON name of the wrong field, for KindInvalid
	Wait    time.Duration // until it works again, for KindTooMany
}

func (e *Error) Error() string {
	if e.Field != "" {
		return e.Field + ": " + e.Message
	}
	return e.Message
}

// NotFound reports that a thing, such as "customer", does not exist.
func NotFound(what string) error {
	return &Error{Kind: KindNotFound, Code: "not_found", Message: what + " not found"}
}

// Conflict reports that the current data does not allow the change. The code is
// the project's own, such as "email_taken".
func Conflict(code, message string) error {
	return &Error{Kind: KindConflict, Code: code, Message: message}
}

// Invalid reports a wrong value in one field of the input.
func Invalid(field, message string) error {
	return &Error{Kind: KindInvalid, Code: "invalid", Message: message, Field: field}
}

// TooMany reports that somebody did something too often, and has to wait.
func TooMany(message string, wait time.Duration) error {
	return &Error{Kind: KindTooMany, Code: "too_many_requests", Message: message, Wait: wait}
}
