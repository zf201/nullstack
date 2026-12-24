package apperr

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestErrorsKeepTheirMeaningWhenWrapped(t *testing.T) {
	for _, c := range []struct {
		err  error
		want Error
		text string
	}{
		{NotFound("customer"), Error{Kind: KindNotFound, Code: "not_found", Message: "customer not found"}, "customer not found"},
		{Conflict("email_taken", "email is taken"), Error{Kind: KindConflict, Code: "email_taken", Message: "email is taken"}, "email is taken"},
		{Invalid("name", "must not be blank"), Error{Kind: KindInvalid, Code: "invalid", Field: "name", Message: "must not be blank"}, "name: must not be blank"},
		{TooMany("wait a moment", time.Minute), Error{Kind: KindTooMany, Code: "too_many_requests", Message: "wait a moment", Wait: time.Minute}, "wait a moment"},
	} {
		var got *Error
		if !errors.As(fmt.Errorf("create: %w", c.err), &got) || *got != c.want {
			t.Errorf("wrapped %v = %+v, want %+v", c.err, got, c.want)
		}
		if c.err.Error() != c.text {
			t.Errorf("Error() = %q, want %q", c.err.Error(), c.text)
		}
	}
}
