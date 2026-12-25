package httpx_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

const appOrigin = "https://app.example.com"

// fromSite sends a request as a browser does from a page on origin.
func fromSite(h http.Handler, method, path, origin string, headers ...string) *http.Response {
	r := httptest.NewRequest(method, path, nil)
	if method == "POST" {
		r = httptest.NewRequest(method, path, strings.NewReader(`{"name":"Ana"}`))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("Origin", origin)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Result()
}

func preflight(h http.Handler, path, origin string) *http.Response {
	return fromSite(h, "OPTIONS", path, origin, "Access-Control-Request-Method", "POST", "Access-Control-Request-Headers", "content-type")
}

// corsHeaders returns the names of the CORS headers in an answer.
func corsHeaders(res *http.Response) []string {
	var names []string
	for name := range res.Header {
		if strings.HasPrefix(name, "Access-Control-") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func wantHeaders(t *testing.T, res *http.Response, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if got := strings.Join(res.Header.Values(name), "|"); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

// corsAPI has GET for everyone and POST for signed-in users, of which there are none.
func corsAPI(origins ...string) http.Handler {
	api, h, _ := newAPIAllowing(origins, testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), ok)
	private := operation("POST", "/api/private")
	private.OperationID = "private"
	httpx.Register(api, httpx.SignedIn(), private, echo)
	public := operation("POST", "/api/things")
	public.OperationID = "public"
	httpx.Register(api, httpx.Public(), public, echo)
	return h
}

func TestCORS(t *testing.T) {
	h := corsAPI("http://localhost:5173", appOrigin)

	t.Run("allowed", func(t *testing.T) {
		for _, c := range []struct {
			method, path string
			status       int
		}{
			{"GET", "/api/things", 200},
			{"POST", "/api/things", 200}, // passes the cross-site check
			{"POST", "/api/private", 401},
			{"GET", "/api/nope", 404},
			{"OPTIONS", "/api/things", 405}, // not a preflight
		} {
			res := fromSite(h, c.method, c.path, appOrigin)
			if res.StatusCode != c.status {
				t.Errorf("%s %s = %d, want %d", c.method, c.path, res.StatusCode, c.status)
			}
			wantHeaders(t, res, map[string]string{
				"Access-Control-Allow-Origin":      appOrigin,
				"Access-Control-Allow-Credentials": "true",
				"Access-Control-Expose-Headers":    "X-Request-Id",
				"Vary":                             "Origin",
			})
		}
	})

	t.Run("preflight without sign-in", func(t *testing.T) {
		res := preflight(h, "/api/private", appOrigin)
		if res.StatusCode != http.StatusNoContent {
			t.Errorf("status = %d, want 204", res.StatusCode)
		}
		wantHeaders(t, res, map[string]string{
			"Access-Control-Allow-Origin":      appOrigin,
			"Access-Control-Allow-Credentials": "true",
			"Access-Control-Allow-Methods":     "GET, HEAD, POST, PUT, PATCH, DELETE",
			"Access-Control-Allow-Headers":     settings.CORSAllowedHeaders,
			"Access-Control-Max-Age":           "600",
			"Vary":                             "Origin",
		})
	})

	t.Run("letter case", func(t *testing.T) {
		res := fromSite(h, "POST", "/api/things", "HTTPS://App.Example.com")
		if res.StatusCode != 200 || len(corsHeaders(res)) == 0 {
			t.Errorf("answer = %d with %v, want 200 with CORS headers", res.StatusCode, corsHeaders(res))
		}
	})

	for _, origin := range []string{
		"https://other.example.com",
		"https://app.example.com.evil.example",
		"https://evil-app.example.com",
		"http://app.example.com",
		"https://app.example.com:8443",
		"null",
		"",
	} {
		t.Run("refused "+origin, func(t *testing.T) {
			for method, status := range map[string]int{"GET": 200, "POST": 403} {
				res := fromSite(h, method, "/api/things", origin)
				if res.StatusCode != status || corsHeaders(res) != nil {
					t.Errorf("%s = %d with %v, want %d without CORS headers", method, res.StatusCode, corsHeaders(res), status)
				}
				wantHeaders(t, res, map[string]string{"Vary": "Origin"}) // a cache must not give this answer to an allowed site
			}
			if res := preflight(h, "/api/things", origin); res.StatusCode < 400 || corsHeaders(res) != nil {
				t.Errorf("preflight = %d with %v, want an error without CORS headers", res.StatusCode, corsHeaders(res))
			}
		})
	}
}

func TestCORSIsOffByDefault(t *testing.T) {
	h := corsAPI()
	for _, res := range []*http.Response{
		fromSite(h, "GET", "/api/things", appOrigin),
		fromSite(h, "POST", "/api/things", appOrigin),
		fromSite(h, "GET", "/api/things", ""),
		fromSite(h, "GET", "/api/nope", "null"),
		preflight(h, "/api/things", appOrigin),
	} {
		if corsHeaders(res) != nil || res.Header.Get("Vary") != "" {
			t.Errorf("%d answer has %v and Vary %q, want neither", res.StatusCode, corsHeaders(res), res.Header.Get("Vary"))
		}
	}
	if res := fromSite(h, "POST", "/api/things", appOrigin); res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site POST = %d, want 403", res.StatusCode)
	}
}

// Without the headers the other site would see a network error and not a problem.
func TestCORSOnUnexpectedErrors(t *testing.T) {
	api, h, _ := newAPIAllowing([]string{appOrigin}, testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), failing(errors.New("broken")))
	res := fromSite(h, "GET", "/api/things", appOrigin)
	if res.StatusCode != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", res.StatusCode)
	}
	wantHeaders(t, res, map[string]string{"Access-Control-Allow-Origin": appOrigin})
}
