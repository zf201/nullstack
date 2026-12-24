package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/platform/apperr"
)

// Problem is the body of every failed API answer.
type Problem struct {
	Status int          `json:"status" doc:"HTTP status code"`
	Title  string       `json:"title" doc:"What went wrong, for people"`
	Code   string       `json:"code" doc:"What went wrong, for programs, such as not_found"`
	Errors []FieldError `json:"errors,omitempty" nullable:"false" doc:"The wrong fields of the input"`
}

// FieldError says what is wrong with one field. Field is its JSON name, such as
// "items[0].name", and empty when the body as a whole is wrong.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (p *Problem) Error() string { return p.Title }

// GetStatus and ContentType are how Huma asks an error for its status and type.
func (p *Problem) GetStatus() int            { return p.Status }
func (p *Problem) ContentType(string) string { return "application/problem+json" }

const validationFailed = "Validation failed"

// codes holds the statuses whose code is not just their name in snake_case.
var codes = map[int]string{
	http.StatusUnauthorized:          "unauthenticated",
	http.StatusRequestEntityTooLarge: "too_large",
	http.StatusUnprocessableEntity:   "invalid",
	http.StatusInternalServerError:   "internal",
}

// newProblem uses the name of the status if title is empty.
func newProblem(status int, title string) *Problem {
	name := http.StatusText(status)
	if title == "" {
		title = name
	}
	code, ok := codes[status]
	if !ok {
		code = strings.ReplaceAll(strings.ToLower(name), " ", "_")
	}
	return &Problem{Status: status, Title: capitalize(title), Code: code}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Huma makes its own errors through these two variables, which is its only way
// to change their format.
func init() {
	huma.NewError = func(status int, message string, details ...error) huma.StatusError {
		p := newProblem(status, message)
		for _, detail := range details {
			if detail != nil {
				p.Errors = append(p.Errors, fieldError(detail))
			}
		}
		return p
	}
	huma.NewErrorWithContext = func(_ huma.Context, status int, message string, details ...error) huma.StatusError {
		// Only Huma itself calls this. Register handles the errors of handlers,
		// so the one 500 left is a body that is cut off or badly encoded.
		if status == http.StatusInternalServerError {
			return newProblem(http.StatusBadRequest, message)
		}
		return huma.NewError(status, message, details...)
	}
}

// missing finds the name of a missing field in Huma's message. The location is
// then only the object that lacks it.
var missing = regexp.MustCompile(`^expected (?:required )?property (\S+) to be present`)

// fieldError leaves out the value, which Huma would send back.
func fieldError(err error) FieldError {
	detailer, ok := err.(huma.ErrorDetailer)
	if !ok {
		return FieldError{Message: err.Error()}
	}
	detail := detailer.ErrorDetail()
	location := detail.Location
	if m := missing.FindStringSubmatch(detail.Message); m != nil {
		location += "." + m[1]
	}
	// The location starts with where the field is: body, path, query or header.
	_, field, _ := strings.Cut(location, ".")
	return FieldError{Field: field, Message: detail.Message}
}

// expected returns the answer for an error that a handler returned on purpose,
// or nil if the error is unexpected.
func expected(err error) error {
	if e, ok := errors.AsType[*apperr.Error](err); ok {
		switch e.Kind {
		case apperr.KindNotFound:
			return newProblem(http.StatusNotFound, e.Message)
		case apperr.KindConflict:
			p := newProblem(http.StatusConflict, e.Message)
			p.Code = e.Code
			return p
		case apperr.KindInvalid:
			p := newProblem(http.StatusUnprocessableEntity, validationFailed)
			p.Errors = []FieldError{{Field: e.Field, Message: e.Message}}
			return p
		}
	}
	if p, ok := errors.AsType[*Problem](err); ok && p.Status < http.StatusInternalServerError {
		return err // not p: Huma also reads response headers from err
	}
	return nil
}

func writeProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", p.ContentType(""))
	w.WriteHeader(p.Status)
	// A failed write means the client has gone; there is nobody to tell.
	_ = json.NewEncoder(w).Encode(p)
}
