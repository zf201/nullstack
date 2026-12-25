package httpx

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/google/uuid"
)

// User is the person who makes a request.
type User struct {
	ID    uuid.UUID
	Name  string
	Email string
}

// Authenticator finds out who makes a request. It returns nil, nil for a caller
// that is not signed in, and an error only when it cannot tell.
type Authenticator interface {
	User(r *http.Request) (*User, error)
}

type userKey struct{}

// CurrentUser returns the signed-in user of the request, or nil.
func CurrentUser(ctx context.Context) *User {
	user, _ := ctx.Value(userKey{}).(*User)
	return user
}

// Access says who may call an operation. The zero value is not a valid choice,
// so that forgetting it cannot open an operation.
type Access struct{ name string }

// Public lets everyone in, signed in or not.
func Public() Access { return Access{"public"} }

// SignedIn lets in every signed-in user.
func SignedIn() Access { return Access{"signed in"} }

func (a Access) String() string { return a.name }

// require runs before Huma reads the input, so a refused caller learns nothing
// about the input format.
func (a *API) require(access Access) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		r, w := humago.Unwrap(ctx)
		user, err := a.auth.User(r)
		switch {
		case abandoned(r.Context(), err):
			panic(http.ErrAbortHandler) // ends the request without an answer
		case err != nil:
			requestLog(r.Context()).Error("cannot tell who is signed in", "error", err)
			writeProblem(w, newProblem(http.StatusInternalServerError, ""))
		case user != nil && isOfOther(r, user):
			p := newProblem(http.StatusConflict, "Somebody else is signed in now")
			p.Code = "other_user"
			writeProblem(w, p)
		case user != nil || access == Public():
			next(huma.WithValue(ctx, userKey{}, user))
		default:
			writeProblem(w, newProblem(http.StatusUnauthorized, "Not signed in"))
		}
	}
}

// isOfOther reports whether a request comes from a page that shows another user than the
// one whose cookie the browser sends: somebody else has signed in in another window. The
// web app says whom it shows, see web/src/lib/query.ts. Without the header, as from a
// program, there is nothing to compare.
func isOfOther(r *http.Request, user *User) bool {
	shown := r.Header.Get("X-User-Id")
	return shown != "" && shown != user.ID.String()
}
