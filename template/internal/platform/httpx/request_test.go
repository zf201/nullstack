package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/log"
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

// A browser that does not send Sec-Fetch-Site, behind a web server that changes Host.
func TestOwnOriginIsTrusted(t *testing.T) {
	api, h, _ := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("POST", "/api/things"), ok)
	call := func(origin string) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/things", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if got := call("https://app.example.com"); got != http.StatusForbidden {
		t.Errorf("before = %d, want 403", got)
	}
	if err := api.TrustOrigin("https://app.example.com"); err != nil {
		t.Fatal(err)
	}
	if own, other := call("https://app.example.com"), call("https://evil.example.net"); own != http.StatusOK || other != http.StatusForbidden {
		t.Errorf("own origin = %d, another = %d; want 200 and 403", own, other)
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

func TestAbandonedRequest(t *testing.T) {
	gone := func(ctx context.Context) error { return fmt.Errorf("list things: %w", ctx.Err()) }
	broken := func(context.Context) error { return errors.New("broken") }
	for name, c := range map[string]struct {
		auth, handler func(context.Context) error
		unexpected    bool
	}{
		"handler gives up":       {nil, gone, false},
		"authenticator gives up": {gone, nil, false},
		"handler fails":          {nil, broken, true},
		"authenticator fails":    {broken, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, abandon := context.WithCancel(context.Background())
			defer abandon()
			// waitUntilGone leaves the request and returns once the server knows.
			waitUntilGone := func(server context.Context) {
				abandon()
				<-server.Done()
			}
			auth := authFunc(func(server context.Context) error {
				if c.auth == nil {
					return nil
				}
				waitUntilGone(server)
				return c.auth(server)
			})
			api, h, logged := newAPI(auth)
			httpx.Register(api, httpx.Public(), operation("GET", "/api/things"),
				func(server context.Context, _ *struct{}) (*struct{}, error) {
					waitUntilGone(server)
					return nil, c.handler(server)
				})
			server := httptest.NewServer(h)
			defer server.Close()

			r, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/things", nil)
			if err != nil {
				t.Fatal(err)
			}
			if res, err := http.DefaultClient.Do(r); err == nil {
				res.Body.Close()
				t.Fatalf("status = %d, want an abandoned request", res.StatusCode)
			}
			server.Close() // waits for the log lines

			if got := strings.Contains(logged.String(), `"level":"ERROR"`); got != c.unexpected {
				t.Errorf("logged as an error = %t, want %t: %s", got, c.unexpected, logged)
			}
			if got := strings.Contains(logged.String(), `"status":499`); got == c.unexpected {
				t.Errorf("logged with 499 = %t, want %t: %s", got, !c.unexpected, logged)
			}
		})
	}
}

// authFunc signs nobody in, and fails with the error of the function.
type authFunc func(context.Context) error

func (f authFunc) User(r *http.Request) (*httpx.User, error) { return nil, f(r.Context()) }

func TestCancelledWorkOfALiveRequestIsUnexpected(t *testing.T) {
	api, h, logged := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"), failing(fmt.Errorf("list things: %w", context.Canceled)))
	assertHiddenAndLogged(t, testkit.Client(t, h).Get("/api/things"), logged, "context canceled")
}

func TestClientLeavesDuringTheAnswer(t *testing.T) {
	api, h, logged := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"),
		func(context.Context, *struct{}) (*thingOutput, error) {
			// More than the buffers of a connection hold.
			return &thingOutput{thing{Name: strings.Repeat("a", 50_000_000)}}, nil
		})
	var serverErrors bytes.Buffer
	server := httptest.NewUnstartedServer(h)
	server.Config.ErrorLog = slog.NewLogLogger(log.New(&serverErrors).Handler(), slog.LevelError)
	server.Start()
	defer server.Close()

	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	r, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/things", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	leave()
	res.Body.Close()
	server.Close() // waits for the log lines

	if serverErrors.Len() > 0 {
		t.Errorf("the server complains: %s", &serverErrors)
	}
	if strings.Contains(logged.String(), "ERROR") || !strings.Contains(logged.String(), `"status":499`) {
		t.Errorf("log = %s, want only a request with 499", logged)
	}
}

func TestInformationalStatusComesBeforeTheAnswer(t *testing.T) {
	type stream struct{ Body func(huma.Context) }
	api, h, logged := newAPI(testkit.Authenticator{})
	httpx.Register(api, httpx.Public(), operation("GET", "/api/things"),
		func(context.Context, *struct{}) (*stream, error) {
			return &stream{func(ctx huma.Context) {
				ctx.SetStatus(http.StatusEarlyHints)
				ctx.SetStatus(http.StatusAccepted)
			}}, nil
		})
	server := httptest.NewServer(h)
	defer server.Close()

	var early int
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		Got1xxResponse: func(status int, _ textproto.MIMEHeader) error { early = status; return nil },
	})
	r, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/things", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	server.Close() // waits for the log line

	if early != http.StatusEarlyHints || res.StatusCode != http.StatusAccepted {
		t.Errorf("answer = %d, then %d; want 103, then 202", early, res.StatusCode)
	}
	if !strings.Contains(logged.String(), `"status":202`) {
		t.Errorf("log = %s, want status 202", logged)
	}
}
