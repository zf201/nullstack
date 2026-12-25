package httpx_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
)

// A page that still shows somebody else must not change anything for who is signed in now.
func TestChangesOfAnotherUser(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.SignedIn(), operation("POST", "/api/things"), ok)
	bor := &httpx.User{ID: uuid.New(), Name: "Bor"}
	client := testkit.Client(t, h).As(bor)
	client.Post("/api/things", nil).Want(http.StatusOK) // such as a program, which does not say it
	client.With("X-User-Id", bor.ID.String()).Post("/api/things", nil).Want(http.StatusOK)
	for _, other := range []string{uuid.NewString(), "x"} {
		if p := client.With("X-User-Id", other).Post("/api/things", nil).Problem(http.StatusConflict); p.Code != "other_user" {
			t.Errorf("problem = %+v, want other_user", p)
		}
	}
	client.As(nil).With("X-User-Id", bor.ID.String()).Post("/api/things", nil).Problem(http.StatusUnauthorized)
}

func TestAccess(t *testing.T) {
	user := &httpx.User{Email: "ana@example.com"}
	for _, c := range []struct {
		access              httpx.Access
		anonymous, signedIn int
	}{
		{httpx.Public(), 200, 200},
		{httpx.SignedIn(), 401, 200},
	} {
		t.Run(c.access.String(), func(t *testing.T) {
			api, h, _ := newAPI(testkit.Authenticator{})
			httpx.Register(api, c.access, operation("GET", "/api/things"), ok)
			client := testkit.Client(t, h)

			client.As(user).Get("/api/things").Want(c.signedIn)
			res := client.Get("/api/things").Want(c.anonymous)
			if c.anonymous == http.StatusUnauthorized && res.Problem(c.anonymous).Code != "unauthenticated" {
				t.Errorf("body = %s, want code unauthenticated", res.Body)
			}
		})
	}
}

func TestAccessComesBeforeTheBody(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.SignedIn(), operation("POST", "/api/things"), echo)
	if p := testkit.Client(t, h).Post("/api/things", "wrong").Problem(http.StatusUnauthorized); len(p.Errors) != 0 {
		t.Errorf("an anonymous caller learns about the input: %+v", p)
	}
}

func TestCurrentUser(t *testing.T) {
	var got *httpx.User
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"),
		func(ctx context.Context, _ *struct{}) (*struct{}, error) {
			got = httpx.CurrentUser(ctx)
			return nil, nil
		})
	client := testkit.Client(t, h)

	client.As(&httpx.User{Email: "ana@example.com"}).Get("/api/things").Want(http.StatusNoContent)
	if got == nil || got.Email != "ana@example.com" {
		t.Errorf("CurrentUser = %+v, want ana", got)
	}
	client.Get("/api/things").Want(http.StatusNoContent)
	if got != nil {
		t.Errorf("CurrentUser = %+v, want nil: As must not change the client it is called on", got)
	}
}

// brokenAuth also returns a user, which must not be trusted.
type brokenAuth struct{}

func (brokenAuth) User(*http.Request) (*httpx.User, error) {
	return &httpx.User{Email: "ana@example.com"}, errors.New("sessions table is gone")
}

func TestBrokenAuthenticatorIsAnError(t *testing.T) {
	for _, access := range []httpx.Access{httpx.Public(), httpx.SignedIn()} {
		t.Run(access.String(), func(t *testing.T) {
			api, h, logged := newAPI(brokenAuth{})
			httpx.Register(api, access, operation("GET", "/api/things"), ok)
			assertHiddenAndLogged(t, testkit.Client(t, h).Get("/api/things"), logged, "sessions table is gone")
		})
	}
}
