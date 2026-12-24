package httpx_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
)

func TestAccess(t *testing.T) {
	users := map[string]*httpx.User{"anonymous": nil, "member": {Role: "member"}, "admin": {Role: "admin"}}
	for _, c := range []struct {
		access httpx.Access
		want   map[string]int
	}{
		{httpx.Public(), map[string]int{"anonymous": 200, "member": 200, "admin": 200}},
		{httpx.SignedIn(), map[string]int{"anonymous": 401, "member": 200, "admin": 200}},
		{httpx.Role("admin"), map[string]int{"anonymous": 401, "member": 403, "admin": 200}},
		{httpx.Role("owner", "member"), map[string]int{"anonymous": 401, "member": 200, "admin": 403}},
	} {
		api, h, _ := newAPI(testkit.Authenticator{})
		httpx.Register(api, c.access, operation("GET", "/api/things"), ok)
		for name, want := range c.want {
			t.Run(c.access.String()+"/"+name, func(t *testing.T) {
				res := testkit.Client(t, h).As(users[name]).Get("/api/things")
				if code := map[int]string{401: "unauthenticated", 403: "forbidden"}[want]; code == "" {
					res.Want(want)
				} else if p := res.Problem(want); p.Code != code {
					t.Errorf("code = %q, want %q", p.Code, code)
				}
				if got := c.access.Allows(users[name]); got != (want == 200) {
					t.Errorf("Allows = %t, but the answer is %d", got, want)
				}
			})
		}
	}
}

func TestRoleNeedsNames(t *testing.T) {
	for _, roles := range [][]string{nil, {""}, {"admin", ""}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Role(%q) did not panic", roles)
				}
			}()
			httpx.Role(roles...)
		}()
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

	client.As(&httpx.User{Email: "ana@example.com", Role: "member"}).Get("/api/things").Want(http.StatusNoContent)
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
	return &httpx.User{Role: "admin"}, errors.New("sessions table is gone")
}

func TestBrokenAuthenticatorIsAnError(t *testing.T) {
	for _, access := range []httpx.Access{httpx.Public(), httpx.SignedIn(), httpx.Role("admin")} {
		t.Run(access.String(), func(t *testing.T) {
			api, h, logged := newAPI(brokenAuth{})
			httpx.Register(api, access, operation("GET", "/api/things"), ok)
			assertHiddenAndLogged(t, testkit.Client(t, h).Get("/api/things"), logged, "sessions table is gone")
		})
	}
}
