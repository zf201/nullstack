package testkit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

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
}

// Client returns a client that is not signed in. For As to work, h must be built
// with Authenticator.
func Client(t testing.TB, h http.Handler) *APIClient {
	return &APIClient{t: t, handler: h}
}

// As returns a client signed in as user; nil is not signed in.
func (c *APIClient) As(user *httpx.User) *APIClient {
	return &APIClient{t: c.t, handler: c.handler, user: user}
}

func (c *APIClient) Get(path string) *Response {
	c.t.Helper()
	return c.Do("GET", path, nil)
}

func (c *APIClient) Post(path string, body any) *Response {
	c.t.Helper()
	return c.Do("POST", path, body)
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
	r = r.WithContext(context.WithValue(r.Context(), userKey{}, c.user))
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, r)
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
