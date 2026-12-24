package httpx_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
)

func TestUnknownRoutesAreProblems(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), ok)
	client := testkit.Client(t, h)

	if p := client.Get("/api/nope").Problem(http.StatusNotFound); p.Code != "not_found" {
		t.Errorf("code = %q, want not_found", p.Code)
	}
	res := client.Do("DELETE", "/api/things", nil)
	if p := res.Problem(http.StatusMethodNotAllowed); p.Code != "method_not_allowed" {
		t.Errorf("code = %q, want method_not_allowed", p.Code)
	}
	if got := res.Header.Get("Allow"); got != "GET, HEAD" {
		t.Errorf("Allow = %q, want GET, HEAD", got)
	}
}

func TestCrossSiteRefused(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"), echo)
	for site, want := range map[string]int{"cross-site": 403, "same-site": 403, "same-origin": 200} {
		r := httptest.NewRequest("POST", "/api/things", strings.NewReader(`{"name":"Ana"}`))
		r.Header.Set("Sec-Fetch-Site", site)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("%s = %d, want %d", site, rec.Code, want)
		}
		if want == 403 && !strings.Contains(rec.Body.String(), `"code":"cross_site"`) {
			t.Errorf("%s body = %s, want code cross_site", site, rec.Body)
		}
	}
}

func TestEveryRequestIsLoggedWithoutPersonalData(t *testing.T) {
	type input struct {
		ID   string `path:"id"`
		Body thing
	}
	api, h, logged := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.SignedIn(), operation("POST", "/api/things/{id}"),
		func(context.Context, *input) (*struct{}, error) { return nil, nil })
	client := testkit.Client(t, h)
	user := &httpx.User{Email: "secret@example.com"}

	for _, c := range []struct {
		name, method, path string
		user               *httpx.User
		route              string
		status             int
	}{
		{"accepted", "POST", "/api/things/secret?q=secret", user, "/api/things/{id}", 204},
		{"refused", "POST", "/api/things/secret?q=secret", nil, "/api/things/{id}", 401},
		{"unknown", "GET", "/api/secret?q=secret", user, "", 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			logged.Reset()
			res := client.As(c.user).Do(c.method, c.path, thing{Name: "secret"}).Want(c.status)

			line := logged.String()
			if strings.Count(line, "\n") != 1 || strings.Contains(line, "secret") {
				t.Errorf("log = %s, want one line without data", line)
			}
			var entry map[string]any
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]any{
				"msg": "request", "method": c.method, "route": c.route, "status": float64(c.status), "requestId": res.Header.Get("X-Request-Id"),
			} {
				if entry[key] != want {
					t.Errorf("%s = %v, want %v", key, entry[key], want)
				}
			}
			if _, ok := entry["durationMs"].(float64); !ok {
				t.Errorf("no duration in %s", line)
			}
		})
	}
}

func TestAnswerHeaders(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), ok)
	seen := map[string]bool{"chosen-by-client": true}
	for _, path := range []string{"/api/things", "/api/things", "/api/nope"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("X-Request-Id", "chosen-by-client")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)

		id := rec.Header().Get("X-Request-Id")
		if uuid.Validate(id) != nil || seen[id] {
			t.Errorf("%s: X-Request-Id = %q, want a new UUID", path, id)
		}
		seen[id] = true
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q", path, got)
		}
	}
}

func TestServerSurvivesPanics(t *testing.T) {
	type stream struct{ Body func(huma.Context) }
	api, h, logged := newAPI(testkit.Authenticator{})
	before, after := operation("GET", "/api/before"), operation("GET", "/api/after")
	before.OperationID, after.OperationID = "before", "after"
	httpx.Register(api, httpx.Public(), before, func(context.Context, *struct{}) (*struct{}, error) { panic("early") })
	httpx.Register(api, httpx.Public(), after, func(context.Context, *struct{}) (*stream, error) {
		return &stream{func(ctx huma.Context) {
			ctx.BodyWriter().Write([]byte("half an ans"))
			panic("late")
		}}, nil
	})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), ok)
	server := httptest.NewServer(h)
	defer server.Close()

	get := func(path string) (int, error) {
		res, err := http.Get(server.URL + path)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		_, err = io.Copy(io.Discard, res.Body)
		return res.StatusCode, err
	}
	if status, err := get("/api/before"); status != 500 || err != nil {
		t.Errorf("early panic = %d, %v; want 500", status, err)
	}
	// Half an answer must not look like a whole one.
	if status, err := get("/api/after"); err == nil {
		t.Errorf("late panic = %d, want a broken connection", status)
	}
	if status, err := get("/api/things"); status != 200 || err != nil {
		t.Errorf("next request = %d, %v; want 200", status, err)
	}
	server.Close() // waits for the log lines
	for _, want := range []string{"early", "late", "request_test.go"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log lacks %q: %s", want, logged)
		}
	}
}
