package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

type thing struct {
	Name string  `json:"name" minLength:"2"`
	Size float64 `json:"size,omitempty"`
}

type thingInput struct{ Body thing }

type thingOutput struct{ Body thing }

// newAPI returns an API, the handler that serves it, and what it logs.
func newAPI(auth httpx.Authenticator) (*httpx.API, http.Handler, *bytes.Buffer) {
	return newAPIAllowing(nil, auth)
}

// newAPIAllowing also lets browsers call the API from sites on origins.
func newAPIAllowing(origins []string, auth httpx.Authenticator) (*httpx.API, http.Handler, *bytes.Buffer) {
	var logged bytes.Buffer
	mux := http.NewServeMux()
	return httpx.NewAPI(mux, "v1", origins, auth, log.New(&logged)), mux, &logged
}

func operation(method, path string) huma.Operation {
	return huma.Operation{OperationID: "test-operation", Method: method, Path: path}
}

func ok(context.Context, *struct{}) (*thingOutput, error) {
	return &thingOutput{thing{Name: "Ana"}}, nil
}

func echo(_ context.Context, in *thingInput) (*thingOutput, error) {
	return &thingOutput{in.Body}, nil
}

func failing(err error) func(context.Context, *struct{}) (*thingOutput, error) {
	return func(context.Context, *struct{}) (*thingOutput, error) { return nil, err }
}

func TestRegisterRefusesUnsafeOperations(t *testing.T) {
	for name, c := range map[string]struct {
		access httpx.Access
		path   string
	}{
		"without access":     {httpx.Access{}, "/api/things"},
		"outside the prefix": {httpx.Public(), "/things"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if v := recover(); !strings.Contains(fmt.Sprint(v), "test-operation") {
					t.Errorf("panic = %v, want one that names the operation", v)
				}
			}()
			api, _, _ := newAPI(testkit.Authenticator{})
			httpx.Register(api, c.access, operation("GET", c.path), ok)
		})
	}
}

func TestDeleteByID(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	var deleted uuid.UUID
	httpx.Register(api, httpx.Public(), operation("DELETE", "/api/things/{id}"),
		func(_ context.Context, in *httpx.ByID) (*httpx.NoContent, error) {
			deleted = in.ID
			return nil, nil
		})
	id := uuid.New()
	if body := testkit.Client(t, h).Do("DELETE", "/api/things/"+id.String(), nil).Want(http.StatusNoContent).Body; len(body) > 0 || deleted != id {
		t.Errorf("body = %s, deleted = %v; want no body, and %v", body, deleted, id)
	}
}

func TestValidationProblem(t *testing.T) {
	type input struct {
		httpx.ByID
		Limit int `query:"limit" maximum:"10"`
		Body  struct {
			Name  string  `json:"name"`
			Items []thing `json:"items,omitempty"`
		}
	}
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things/{id}"),
		func(context.Context, *input) (*struct{}, error) { return nil, nil })

	const id = "/api/things/7b0f8a86-0f0e-4b8f-9a53-0d6b8f3b1c11"
	for name, c := range map[string]struct{ path, body, field string }{
		"missing":         {id, `{}`, "name"},
		"nested":          {id, `{"name":"Ana","items":[{"name":"x"}]}`, "items[0].name"},
		"missing in item": {id, `{"name":"Ana","items":[{}]}`, "items[0].name"},
		"unknown":         {id, `{"name":"Ana","other":1}`, "other"},
		"query":           {id + "?limit=11", `{"name":"Ana"}`, "limit"},
		"path":            {"/api/things/not-a-uuid", `{"name":"Ana"}`, "id"},
		"not a map":       {id, `[]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := testkit.Client(t, h).Do("POST", c.path, json.RawMessage(c.body)).Problem(http.StatusUnprocessableEntity)
			if p.Code != "invalid" || len(p.Errors) != 1 || p.Errors[0].Field != c.field || p.Errors[0].Message == "" {
				t.Errorf("problem = %+v, want invalid with field %q", p, c.field)
			}
		})
	}
}

func TestHandlerErrorsBecomeProblems(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"not found": {apperr.NotFound("customer"), `{"status":404,"title":"Customer not found","code":"not_found"}`},
		"conflict":  {apperr.Conflict("email_taken", "This email is taken"), `{"status":409,"title":"This email is taken","code":"email_taken"}`},
		"no ASCII":  {apperr.Conflict("code_used", "šifra je zasedena"), `{"status":409,"title":"Šifra je zasedena","code":"code_used"}`},
		"no title":  {apperr.Conflict("code_used", ""), `{"status":409,"title":"Conflict","code":"code_used"}`},
		"invalid": {apperr.Invalid("name", "must not be blank"),
			`{"status":422,"title":"Validation failed","code":"invalid","errors":[{"field":"name","message":"must not be blank"}]}`},
		"wrapped": {fmt.Errorf("internal detail: %w", apperr.NotFound("customer")), `{"status":404,"title":"Customer not found","code":"not_found"}`},
		"huma":    {huma.Error429TooManyRequests("slow down"), `{"status":429,"title":"Slow down","code":"too_many_requests"}`},
	} {
		t.Run(name, func(t *testing.T) {
			api, h, logged := newAPI(testkit.Authenticator{})
			httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), failing(c.err))
			res := testkit.Client(t, h).Get("/api/things")
			if got := strings.TrimSpace(string(res.Body)); got != c.want {
				t.Errorf("body = %s, want %s", got, c.want)
			}
			if got := res.Header.Get("Content-Type"); got != "application/problem+json" {
				t.Errorf("Content-Type = %q", got)
			}
			if strings.Contains(logged.String(), "ERROR") {
				t.Errorf("an expected error is logged as unexpected: %s", logged)
			}
		})
	}
}

func TestUnexpectedErrorIsHidden(t *testing.T) {
	secret := errors.New("the password=x")
	for name, handler := range map[string]func(context.Context, *struct{}) (*thingOutput, error){
		"error":      failing(secret),
		"huma error": failing(huma.Error500InternalServerError("the password=x")),
		"panic":      func(context.Context, *struct{}) (*thingOutput, error) { panic(secret) },
	} {
		t.Run(name, func(t *testing.T) {
			api, h, logged := newAPI(testkit.Authenticator{})
			httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), handler)
			res := testkit.Client(t, h).Get("/api/things")
			assertHiddenAndLogged(t, res, logged, "password=x")
		})
	}
}

// resolvedInput fails in the way the caller asks for, before the handler runs.
type resolvedInput struct {
	Failure string `query:"failure"`
}

func (in *resolvedInput) Resolve(huma.Context) []error {
	return map[string][]error{
		"detail":      {&huma.ErrorDetail{Location: "query.failure", Message: "shown"}},
		"apperr":      {fmt.Errorf("the password=x: %w", apperr.Invalid("failure", "shown"))},
		"plain":       {errors.New("the password=x")},
		"huma 500":    {huma.Error500InternalServerError("the password=x")},
		"huma cause":  {huma.Error500InternalServerError("failed", errors.New("the password=x"))},
		"unavailable": {huma.Error503ServiceUnavailable("the password=x")},
	}[in.Failure]
}

func TestResolverErrors(t *testing.T) {
	for failure, c := range map[string]struct {
		status int
		code   string
		shown  bool
	}{
		"detail":      {422, "invalid", true},
		"apperr":      {422, "invalid", true},
		"plain":       {422, "invalid", false},
		"huma 500":    {500, "internal", false},
		"huma cause":  {500, "internal", false},
		"unavailable": {500, "internal", false},
	} {
		t.Run(failure, func(t *testing.T) {
			api, h, logged := newAPI(testkit.Authenticator{})
			httpx.Register(api, httpx.Public(), operation("GET", "/api/things"),
				func(context.Context, *resolvedInput) (*struct{}, error) { return nil, nil })
			res := testkit.Client(t, h).Get("/api/things?failure=" + url.QueryEscape(failure))

			p := res.Problem(c.status)
			if p.Code != c.code {
				t.Errorf("code = %q, want %q", p.Code, c.code)
			}
			if c.shown {
				if want := (httpx.FieldError{Field: "failure", Message: "shown"}); len(p.Errors) != 1 || p.Errors[0] != want {
					t.Errorf("errors = %+v, want only %+v", p.Errors, want)
				}
				if strings.Contains(logged.String(), "ERROR") {
					t.Errorf("an expected error is logged as unexpected: %s", logged)
				}
				return
			}
			assertHidden(t, res, logged, "password=x")
		})
	}
}

func TestCauseOfAHumaErrorIsHidden(t *testing.T) {
	cause := errors.New("the password=x")
	for name, c := range map[string]struct {
		err    error
		status int
	}{
		"not found": {huma.Error404NotFound("no", cause), 404},
		"internal":  {huma.Error500InternalServerError("no", cause), 500},
	} {
		t.Run(name, func(t *testing.T) {
			api, h, logged := newAPI(testkit.Authenticator{})
			httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), failing(c.err))
			res := testkit.Client(t, h).Get("/api/things")
			if p := res.Problem(c.status); len(p.Errors) != 0 {
				t.Errorf("errors = %+v, want none", p.Errors)
			}
			assertHidden(t, res, logged, "password=x")
		})
	}
}

func assertHiddenAndLogged(t *testing.T, res *testkit.Response, logged *bytes.Buffer, secret string) {
	t.Helper()
	if p := res.Problem(http.StatusInternalServerError); p.Code != "internal" {
		t.Errorf("code = %q, want internal", p.Code)
	}
	assertHidden(t, res, logged, secret)
}

// assertHidden checks that the secret is in the first log line, with the request
// ID, and not in the answer.
func assertHidden(t *testing.T, res *testkit.Response, logged *bytes.Buffer, secret string) {
	t.Helper()
	if strings.Contains(string(res.Body), secret) {
		t.Errorf("body shows the error: %s", res.Body)
	}
	line, _, _ := strings.Cut(logged.String(), "\n")
	var entry struct{ Level, Error, RequestID string }
	if err := json.Unmarshal([]byte(line), &entry); err != nil {
		t.Fatalf("log line %q: %v", line, err)
	}
	if entry.Level != "ERROR" || !strings.Contains(entry.Error, secret) || entry.RequestID != res.Header.Get("X-Request-Id") {
		t.Errorf("log = %s, want the error with the request ID", line)
	}
}

func TestResponseThatCannotBeEncodedIsAnError(t *testing.T) {
	api, h, logged := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"),
		func(context.Context, *struct{}) (*thingOutput, error) {
			return &thingOutput{thing{Name: "Ana", Size: math.NaN()}}, nil
		})
	assertHiddenAndLogged(t, testkit.Client(t, h).Get("/api/things"), logged, "NaN")
}

func TestUnreadableBodies(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"), echo)
	server := httptest.NewServer(h)
	defer server.Close()

	for name, c := range map[string]struct {
		contentType, body string
		status            int
		code              string
	}{
		"empty":        {"application/json", "", 400, "bad_request"},
		"not JSON":     {"application/json", "{", 400, "bad_request"},
		"other format": {"text/plain", "name", 415, "unsupported_media_type"},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := http.Post(server.URL+"/api/things", c.contentType, strings.NewReader(c.body))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			var p httpx.Problem
			if err := json.NewDecoder(res.Body).Decode(&p); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != c.status || p.Status != c.status || p.Code != c.code {
				t.Errorf("answer = %d, %+v; want %d %s", res.StatusCode, p, c.status, c.code)
			}
		})
	}
}

// brokenBody fails like a request that is cut off or badly encoded.
type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, errors.New("malformed chunked encoding") }

func TestBrokenBodyIsTheClientsFault(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"), echo)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/things", brokenBody{}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"bad_request"`) {
		t.Errorf("answer = %d %s, want 400 bad_request", rec.Code, rec.Body)
	}
}

func TestBodyLimit(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"), echo)
	client := testkit.Client(t, h)

	longest := strings.Repeat("a", settings.MaxBodyBytes-len(`{"name":""}`))
	client.Post("/api/things", thing{Name: longest}).Want(http.StatusOK)
	if p := client.Post("/api/things", thing{Name: longest + "a"}).Problem(http.StatusRequestEntityTooLarge); p.Code != "too_large" {
		t.Errorf("code = %q, want too_large", p.Code)
	}
}

func TestUploadLimit(t *testing.T) {
	type upload struct{ RawBody multipart.Form }
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"),
		func(context.Context, *upload) (*struct{}, error) { return nil, nil })

	for size, want := range map[int]int{settings.MaxBodyBytes / 2: http.StatusNoContent, settings.MaxBodyBytes: http.StatusRequestEntityTooLarge} {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("filename", "a.txt")
		if err != nil {
			t.Fatal(err)
		}
		file.Write(make([]byte, size))
		form.Close()
		r := httptest.NewRequest("POST", "/api/things", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("%d bytes = %d, want %d: %s", size, rec.Code, want, rec.Body)
		}
	}
}

func TestDocumentIsStableAndNotServed(t *testing.T) {
	build := func() (*httpx.API, http.Handler) {
		api, h, _ := newAPI(testkit.Authenticator{})
		httpx.Register(api, httpx.SignedIn(), operation("POST", "/api/things"), echo)
		return api, h
	}
	document := func(api *httpx.API) string {
		t.Helper()
		b, err := api.OpenAPI()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	api, h := build()
	first := document(api)
	for range 20 {
		again, _ := build()
		if document(again) != first {
			t.Fatal("the document differs between builds")
		}
	}
	for _, want := range []string{"\n  \"openapi\": ", `"operationId": "test-operation"`, `"x-access": "signed in"`, `"application/problem+json"`} {
		if !strings.Contains(first, want) {
			t.Errorf("document lacks %s:\n%s", want, first)
		}
	}

	if strings.Contains(first, "$schema") {
		t.Errorf("document promises a $schema field:\n%s", first)
	}

	for _, path := range []string{"/openapi.json", "/openapi.yaml", "/docs", "/schemas/Thing.json",
		"/api/openapi.json", "/api/docs", "/api/schemas/Thing.json"} {
		testkit.Client(t, h).Get(path).Want(http.StatusNotFound)
	}

	res := testkit.Client(t, h).As(&httpx.User{}).Post("/api/things", thing{Name: "Ana"}).Want(http.StatusOK)
	if got := strings.TrimSpace(string(res.Body)); got != `{"name":"Ana"}` || res.Header.Get("Link") != "" {
		t.Errorf("answer = %s, Link %q; want only the data", got, res.Header.Get("Link"))
	}
}

func TestOperations(t *testing.T) {
	api, _, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.SignedIn(), operation("GET", "/api/things"), ok)
	got := api.Operations()
	if len(got) != 1 {
		t.Fatalf("operations = %+v, want one", got)
	}
	op := got[0]
	if op.Method != "GET" || op.Path != "/api/things" || op.ID != "test-operation" || op.Access.String() != "signed in" {
		t.Errorf("operation = %+v", op)
	}
}
