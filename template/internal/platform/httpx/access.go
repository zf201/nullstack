package httpx

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/google/uuid"
)

// User is the person who makes a request.
type User struct {
	ID    uuid.UUID
	Email string
	Role  string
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
type Access struct {
	level level
	roles []string
}

type level int

const (
	levelPublic level = iota + 1
	levelSignedIn
	levelRole
)

// Public lets everyone in, signed in or not.
func Public() Access { return Access{level: levelPublic} }

// SignedIn lets in every signed-in user.
func SignedIn() Access { return Access{level: levelSignedIn} }

// Role lets in signed-in users who have one of the roles.
func Role(roles ...string) Access {
	if len(roles) == 0 || slices.Contains(roles, "") {
		panic("httpx.Role needs the names of the roles")
	}
	return Access{level: levelRole, roles: slices.Clone(roles)}
}

// Allows reports whether user may call the operation; nil is not signed in.
func (a Access) Allows(user *User) bool {
	switch a.level {
	case levelPublic:
		return true
	case levelSignedIn:
		return user != nil
	case levelRole:
		return user != nil && slices.Contains(a.roles, user.Role)
	default:
		return false
	}
}

func (a Access) String() string {
	switch a.level {
	case levelPublic:
		return "public"
	case levelSignedIn:
		return "signed in"
	case levelRole:
		return "role " + strings.Join(a.roles, ", ")
	default:
		return "not declared"
	}
}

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
		case access.Allows(user):
			next(huma.WithValue(ctx, userKey{}, user))
		case user == nil:
			writeProblem(w, newProblem(http.StatusUnauthorized, "Not signed in"))
		default:
			writeProblem(w, newProblem(http.StatusForbidden, "Not allowed"))
		}
	}
}
