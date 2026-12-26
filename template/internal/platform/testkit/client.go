package testkit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/httpx"
)

type userKey struct{}

// Authenticator signs in the user chosen with APIClient.As. The user travels in
// the request's context, which no request over a network can set.
type Authenticator struct{}

func (Authenticator) User(r *http.Request) (*httpx.User, error) {
	user, _ := r.Context().Value(userKey{}).(*httpx.User)
	return user, nil
}

// APIClient calls a handler directly, without a port.
type APIClient struct {
	t       testing.TB
	handler http.Handler
	user    *httpx.User
	header  http.Header
	cookies map[string]*http.Cookie
}

// User adds a user to the database, for data that belongs to somebody:
//
//	ana := r.api(t).As(testkit.User(t, r.pool, "Ana"))
func User(t testing.TB, pool *pgxpool.Pool, name string) *httpx.User {
	t.Helper()
	user := &httpx.User{Name: name, Email: strings.ToLower(name) + "@example.com"}
	if err := pool.QueryRow(t.Context(), "INSERT INTO users (name, email) VALUES ($1, $2) RETURNING id", user.Name, user.Email).Scan(&user.ID); err != nil {
		t.Fatal(err)
	}
	return user
}

// API returns a client for the operations that register adds, signed in as some user.
func API(t testing.TB, register func(*httpx.API)) *APIClient {
	mux := http.NewServeMux()
	register(httpx.NewAPI(mux, "test", nil, Authenticator{}, slog.New(slog.DiscardHandler)))
	return Client(t, mux).As(&httpx.User{ID: uuid.New(), Name: "User", Email: "user@example.com"})
}

// Client returns a client that is not signed in. It keeps cookies as a browser does.
// For As to work, h must be built with Authenticator.
func Client(t testing.TB, h http.Handler) *APIClient {
	return &APIClient{t: t, handler: h, header: http.Header{}, cookies: map[string]*http.Cookie{}}
}

// As returns a client signed in as user; nil is not signed in.
func (c *APIClient) As(user *httpx.User) *APIClient {
	other := *c
	other.user = user
	return &other
}

// With returns a client that also sends this header.
func (c *APIClient) With(name, value string) *APIClient {
	other := *c
	other.header = c.header.Clone()
	other.header.Set(name, value)
	return &other
}

// Cookie returns a cookie that the app has set and not removed, or nil.
func (c *APIClient) Cookie(name string) *http.Cookie { return c.cookies[name] }

// SetCookie makes the client send this cookie from now on.
func (c *APIClient) SetCookie(cookie *http.Cookie) { c.cookies[cookie.Name] = cookie }

// Get, Post, Put and Delete call one operation, and return its answer whatever the
// status is. Want and Problem check it:
//
//	r.api(t).Get("/api/customers").Want(http.StatusOK).JSON(&page)
func (c *APIClient) Get(path string) *Response {
	c.t.Helper()
	return c.Do("GET", path, nil)
}

func (c *APIClient) Post(path string, body any) *Response {
	c.t.Helper()
	return c.Do("POST", path, body)
}

func (c *APIClient) Put(path string, body any) *Response {
	c.t.Helper()
	return c.Do("PUT", path, body)
}

func (c *APIClient) Delete(path string) *Response {
	c.t.Helper()
	return c.Do("DELETE", path, nil)
}

// Do sends body as JSON, or no body if it is nil.
func (c *APIClient) Do(method, path string, body any) *Response {
	c.t.Helper()
	var content io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		content = bytes.NewReader(encoded)
	}
	r := httptest.NewRequest(method, path, content)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	maps.Copy(r.Header, c.header)
	for _, cookie := range c.cookies {
		r.AddCookie(cookie)
	}
	r = r.WithContext(context.WithValue(r.Context(), userKey{}, c.user))
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, r)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.MaxAge < 0 {
			delete(c.cookies, cookie.Name)
		} else {
			c.SetCookie(cookie)
		}
	}
	return &Response{t: c.t, Status: rec.Code, Header: rec.Result().Header, Body: rec.Body.Bytes()}
}

// Response is a complete answer.
type Response struct {
	t      testing.TB
	Status int
	Header http.Header
	Body   []byte
}

// Want stops the test if the status is another one.
func (r *Response) Want(status int) *Response {
	r.t.Helper()
	if r.Status != status {
		r.t.Fatalf("status = %d, want %d: %s", r.Status, status, r.Body)
	}
	return r
}

// JSON decodes the body into v.
func (r *Response) JSON(v any) {
	r.t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		r.t.Fatalf("answer is not the expected JSON: %v: %s", err, r.Body)
	}
}

// Problem returns the error answer, and stops the test if it is not one with
// this status.
func (r *Response) Problem(status int) httpx.Problem {
	r.t.Helper()
	r.Want(status)
	if got := r.Header.Get("Content-Type"); got != "application/problem+json" {
		r.t.Fatalf("Content-Type = %q, want a problem: %s", got, r.Body)
	}
	var p httpx.Problem
	r.JSON(&p)
	if p.Status != status {
		r.t.Fatalf("status in the body = %d, want %d", p.Status, status)
	}
	return p
}

// WantInvalid checks that the input was refused, because of this field alone.
func (r *Response) WantInvalid(field string) {
	r.t.Helper()
	p := r.Problem(http.StatusUnprocessableEntity)
	if p.Code != "invalid" || len(p.Errors) != 1 || p.Errors[0].Field != field {
		r.t.Errorf("problem = %+v, want one about %q", p, field)
	}
}
