package users

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/settings"
)

// What the operations take and answer. Caller has the cookies and the network of who
// asks. SetCookie is a list, because one answer may set some cookies and remove others.
type signUpInput struct {
	httpx.Caller
	Body NewUser
}

type signInInput struct {
	httpx.Caller
	Body struct {
		Email string `json:"email" format:"email" maxLength:"254"`
	}
}

type codeInput struct {
	httpx.Caller
	Body struct {
		Code string `json:"code" maxLength:"100" doc:"Letter case, spaces and dashes do not matter"`
	}
}

type updateInput struct{ Body ProfileEdit }

type userOutput struct{ Body User }

type cookiesOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

type signedInOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      User
}

// RegisterHTTP adds the module's operations to the API. With secure, which every app
// at an https address has, the cookies are only sent over https.
func RegisterHTTP(a *httpx.API, s *Service, secure bool) {
	c := cookies{secure}

	httpx.Register(a, httpx.Public(), huma.Operation{
		OperationID: "sign-up",
		Method:      http.MethodPost,
		Path:        "/api/sign-up",
		Summary:     "Ask for a code to make an account",
		Description: "The answer is the same if the address has an account. The code then signs in to it.",
	}, func(ctx context.Context, in *signUpInput) (*cookiesOutput, error) {
		token, err := s.SignUp(ctx, in.Body, c.origin(in.Caller))
		return &cookiesOutput{[]http.Cookie{c.request(token)}}, err
	})

	httpx.Register(a, httpx.Public(), huma.Operation{
		OperationID: "sign-in",
		Method:      http.MethodPost,
		Path:        "/api/sign-in",
		Summary:     "Ask for a code to sign in",
		Description: "The answer is the same if the address has no account. The mail then says so.",
	}, func(ctx context.Context, in *signInInput) (*cookiesOutput, error) {
		token, err := s.SignIn(ctx, in.Body.Email, c.origin(in.Caller))
		return &cookiesOutput{[]http.Cookie{c.request(token)}}, err
	})

	httpx.Register(a, httpx.Public(), huma.Operation{
		OperationID: "enter-code",
		Method:      http.MethodPost,
		Path:        "/api/sign-in/code",
		Summary:     "Sign in with the code from the mail",
		Description: "It works only in the browser that asked for the code.",
	}, func(ctx context.Context, in *codeInput) (*signedInOutput, error) {
		signedIn, err := s.EnterCode(ctx, in.Cookie(c.name(requestCookie)), in.Body.Code)
		if err != nil {
			return nil, err
		}
		// Nobody could end the session that this browser had before.
		if err := s.SignOut(ctx, in.Cookie(c.name(sessionCookie))); err != nil {
			return nil, err
		}
		return &signedInOutput{[]http.Cookie{
			c.make(sessionCookie, signedIn.Session, settings.SessionLongest),
			c.make(knownCookie, signedIn.Known, settings.KnownBrowserAge),
			c.remove(requestCookie),
		}, signedIn.User}, nil
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "sign-out",
		Method:      http.MethodPost,
		Path:        "/api/sign-out",
		Summary:     "Sign out in this browser",
	}, func(ctx context.Context, in *httpx.Caller) (*cookiesOutput, error) {
		return &cookiesOutput{[]http.Cookie{c.remove(sessionCookie)}}, s.SignOut(ctx, in.Cookie(c.name(sessionCookie)))
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "sign-out-everywhere",
		Method:      http.MethodPost,
		Path:        "/api/sign-out/everywhere",
		Summary:     "Sign out in every browser",
	}, func(ctx context.Context, _ *struct{}) (*cookiesOutput, error) {
		return &cookiesOutput{[]http.Cookie{c.remove(sessionCookie)}}, s.SignOutEverywhere(ctx, httpx.CurrentUser(ctx).ID)
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "get-profile",
		Method:      http.MethodGet,
		Path:        "/api/profile",
		Summary:     "Get the own account",
	}, func(ctx context.Context, _ *struct{}) (*userOutput, error) {
		user, err := s.Get(ctx, httpx.CurrentUser(ctx).ID)
		return &userOutput{user}, err
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "update-profile",
		Method:      http.MethodPut,
		Path:        "/api/profile",
		Summary:     "Change the own account",
	}, func(ctx context.Context, in *updateInput) (*userOutput, error) {
		user, err := s.Update(ctx, httpx.CurrentUser(ctx).ID, in.Body)
		return &userOutput{user}, err
	})

	httpx.Register(a, httpx.SignedIn(), huma.Operation{
		OperationID: "delete-account",
		Method:      http.MethodDelete,
		Path:        "/api/profile",
		Summary:     "Delete the own account for good",
	}, func(ctx context.Context, _ *struct{}) (*cookiesOutput, error) {
		return &cookiesOutput{[]http.Cookie{c.remove(sessionCookie), c.remove(knownCookie)}}, s.Delete(ctx, httpx.CurrentUser(ctx).ID)
	})
}

// NewAuthenticator finds out who is signed in by the cookie of the session.
func NewAuthenticator(pool *pgxpool.Pool, secure bool) httpx.Authenticator {
	return authenticator{&Service{pool: pool}, cookies{secure}}
}

// authenticator asks for the user at each request, so that a session that was ended
// elsewhere stops working at once.
type authenticator struct {
	service *Service
	cookies cookies
}

func (a authenticator) User(r *http.Request) (*httpx.User, error) {
	cookie, err := r.Cookie(a.cookies.name(sessionCookie))
	if err != nil {
		return nil, nil // there is none
	}
	user, err := a.service.SessionUser(r.Context(), cookie.Value)
	if err != nil || user == nil {
		return nil, err
	}
	return &httpx.User{ID: user.ID, Name: user.Name, Email: user.Email}, nil
}

const (
	sessionCookie = "session" // who is signed in
	requestCookie = "sign_in" // who waits for a code
	knownCookie   = "known"   // who has signed in here before, see countMail
)

// cookies makes the cookies of this module. secure says that the app is at an https
// address.
type cookies struct{ secure bool }

// name has the prefix __Host-, with which browsers take a cookie only from this host
// itself, over https: another host of the same domain cannot set one here. Without
// https, as in development, some browsers would refuse it. There the name says which
// project it is, as in compose.yaml, because all apps on one computer share their
// cookies, whatever their port.
func (c cookies) name(kind string) string {
	if c.secure {
		return "__Host-" + kind
	}
	return "nullstack-nullapp_" + kind
}

// make returns a cookie that scripts cannot read, and that other sites cannot make a
// browser send along, except by a link to this app.
func (c cookies) make(kind, value string, age time.Duration) http.Cookie {
	return http.Cookie{ //nolint:gosec // G124: Secure is only missing without https
		Name: c.name(kind), Value: value, Path: "/", MaxAge: int(age.Seconds()),
		HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode,
	}
}

// request outlives the code, whose time starts again when a mail is sent late.
func (c cookies) request(token string) http.Cookie {
	return c.make(requestCookie, token, 3*settings.SignInCodeTTL)
}

// remove returns a cookie that is already over, with which the browser deletes its own.
func (c cookies) remove(kind string) http.Cookie {
	return c.make(kind, "", -time.Second)
}

// origin is where a request for a code comes from.
func (c cookies) origin(caller httpx.Caller) Origin {
	return Origin{Network: caller.Network(), Known: caller.Cookie(c.name(knownCookie))}
}
