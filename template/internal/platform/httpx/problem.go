package httpx

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/platform/apperr"
)

// Problem is the body of every failed API answer.
type Problem struct {
	Status int          `json:"status" doc:"HTTP status code"`
	Title  string       `json:"title" doc:"What went wrong, for people"`
	Code   string       `json:"code" doc:"What went wrong, for programs, such as not_found"`
	Errors []FieldError `json:"errors,omitempty" nullable:"false" doc:"The wrong fields of the input"`

	hidden error // the cause, for the log only
}

// FieldError says what is wrong with one field. Field is its JSON name, such as
// "items[0].name", and empty when the body as a whole is wrong.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Error is for the log: it includes what the caller does not see.
func (p *Problem) Error() string {
	if p.hidden != nil {
		return p.Title + ": " + p.hidden.Error()
	}
	return p.Title
}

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
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:]
}

// cannotReadBody is Huma's message for a body that is cut off or badly encoded.
const cannotReadBody = "cannot read request body"

// Huma makes its errors through these two variables, which is its only way to
// change their format.
func init() {
	// This one also makes the errors of huma.Error404NotFound and the like.
	// Register logs what they hide.
	huma.NewError = func(status int, message string, details ...error) huma.StatusError {
		return problemWith(status, message, details)
	}
	// Huma calls this one for input it refuses, which includes the errors of
	// resolvers. A resolver returns an error of apperr for each field that is wrong,
	// and its text is shown word for word. A *huma.ErrorDetail works too, but
	// replaceFixed changes a text that begins like one of Huma's, such as "invalid
	// value: ". Any other error is logged, and the caller learns only that the
	// request failed.
	huma.NewErrorWithContext = func(ctx huma.Context, status int, message string, details ...error) huma.StatusError {
		if status == http.StatusInternalServerError && message == cannotReadBody {
			return newProblem(http.StatusBadRequest, message) // Huma blames the server
		}
		p := problemWith(status, message, details)
		if status < http.StatusInternalServerError && p.hidden == nil {
			return p
		}
		requestLog(ctx.Context()).Error("unexpected error", "error", p)
		if status >= http.StatusInternalServerError {
			return newProblem(http.StatusInternalServerError, "")
		}
		return p
	}
}

// problemWith shows the details that are meant for the caller, and hides others.
func problemWith(status int, message string, details []error) *Problem {
	p := newProblem(status, message)
	for _, detail := range details {
		if field, ok := fieldError(detail); ok {
			p.Errors = append(p.Errors, field)
		} else {
			p.hidden = errors.Join(p.hidden, detail)
		}
	}
	return p
}

// fieldError reports false for an error that is not meant for the caller. It
// leaves out the value, which Huma would send back.
func fieldError(err error) (FieldError, bool) {
	if e, ok := errors.AsType[*apperr.Error](err); ok {
		return FieldError{Field: e.Field, Message: e.Message}, true
	}
	detailer, ok := err.(huma.ErrorDetailer)
	if !ok {
		return FieldError{}, false
	}
	detail := detailer.ErrorDetail()
	location, message := detail.Location, replaceFixed(detail.Message)
	if name, text, ok := replaceMissing(message); ok {
		// The location is only the object that lacks the field.
		location, message = location+"."+name, text
	}
	// The location starts with where the field is: body, path, query or header.
	_, field, _ := strings.Cut(location, ".")
	return FieldError{Field: field, Message: message}, true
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
		case apperr.KindTooMany:
			seconds := strconv.Itoa(int(math.Ceil(e.Wait.Seconds())))
			return huma.ErrorWithHeaders(newProblem(http.StatusTooManyRequests, e.Message), http.Header{"Retry-After": {seconds}})
		}
	}
	if p, ok := errors.AsType[*Problem](err); ok && p.Status < http.StatusInternalServerError {
		return err // not p: Huma also reads response headers from err
	}
	return nil
}

// hidesCause reports whether err is a problem with a cause the caller does not see.
func hidesCause(err error) bool {
	p, ok := errors.AsType[*Problem](err)
	return ok && p.hidden != nil
}

func writeProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", p.ContentType(""))
	w.WriteHeader(p.Status)
	// A failed write means the client has gone; there is nobody to tell.
	_ = json.NewEncoder(w).Encode(p)
}
