package httpx

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/settings"
)

var discard = slog.New(slog.DiscardHandler)

type result struct {
	status int
	err    error
}

// startRequest serves a handler that takes until finish is closed, and returns once
// a request is inside it.
func startRequest(t *testing.T, ctx context.Context, l *slog.Logger, finish <-chan struct{}) (string, <-chan result, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	served := make(chan error, 1)
	answered := make(chan result, 1)
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-finish
	})
	go func() { served <- Serve(ctx, listener, h, l) }()
	addr := listener.Addr().String()
	go func() {
		res, err := http.Get("http://" + addr)
		if err != nil {
			answered <- result{err: err}
			return
		}
		defer res.Body.Close()
		_, err = io.ReadAll(res.Body)
		answered <- result{res.StatusCode, err}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request never reached the handler")
	}
	return addr, answered, served
}

func TestServeFinishesOpenRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finish := make(chan struct{})
	addr, answered, served := startRequest(t, ctx, discard, finish)

	cancel()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			break
		}
		c.Close()
		if time.Now().After(deadline) {
			t.Error("still accepting connections while stopping")
			break
		}
	}
	close(finish)

	if got := <-answered; got.err != nil || got.status != http.StatusOK {
		t.Errorf("open request = %d, %v, want 200", got.status, got.err)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
}

func TestServeCutsRequestsThatOutlastTheLimit(t *testing.T) {
	defer func(d time.Duration) { shutdownTimeout = d }(shutdownTimeout)
	shutdownTimeout = 50 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logged bytes.Buffer
	finish := make(chan struct{})
	defer close(finish)
	_, answered, served := startRequest(t, ctx, slog.New(slog.NewTextHandler(&logged, nil)), finish)
	cancel()

	if got := <-answered; got.err == nil {
		t.Errorf("request got status %d, want a closed connection", got.status)
	}
	// A restart must not look like a crash because one request was stuck.
	if err := <-served; err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	if want := `level=WARN msg="requests cut off at shutdown"`; !strings.Contains(logged.String(), want) {
		t.Errorf("log = %q, want %q", logged.String(), want)
	}
}

// Without limits, clients that send nothing hold connections for good.
func TestServerHasTimeLimits(t *testing.T) {
	srv := newServer(http.NotFoundHandler(), discard)
	if srv.ReadHeaderTimeout != 5*time.Second || srv.IdleTimeout != 2*time.Minute {
		t.Errorf("ReadHeaderTimeout = %v, IdleTimeout = %v; want 5s and 2m", srv.ReadHeaderTimeout, srv.IdleTimeout)
	}
}

// net/http answers "OPTIONS *" by itself, without the handler and what it checks.
func TestOptionsForAllReachesTheHandler(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = newServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }), discard)
	srv.Start()
	defer srv.Close()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodOptions, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.URL.Opaque = "*"
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want that of the handler", res.StatusCode)
	}
}

// A phone with a bad connection needs longer for a file than Huma would wait. But a body
// that never comes ends, also where no operation reads it.
func TestBodiesHaveTimeToArrive(t *testing.T) {
	if settings.RequestReadTimeout < 10*time.Second {
		t.Errorf("RequestReadTimeout = %v is short for a phone", settings.RequestReadTimeout)
	}
	defer func(d time.Duration) { requestReadTimeout = d }(requestReadTimeout)
	requestReadTimeout = 500 * time.Millisecond

	type input struct {
		Body struct {
			Name string `json:"name"`
		}
	}
	mux := http.NewServeMux()
	api := NewAPI(mux, "v1", nil, nobody{}, discard)
	save := func(context.Context, *input) (*struct{}, error) { return nil, nil }
	Register(api, Public(), huma.Operation{OperationID: "save", Method: "POST", Path: "/api/public"}, save)
	Register(api, SignedIn(), huma.Operation{OperationID: "save-mine", Method: "POST", Path: "/api/mine"}, save)
	srv := httptest.NewUnstartedServer(nil)
	srv.Config = newServer(mux, discard)
	srv.Start()
	defer srv.Close()

	for name, c := range map[string]struct {
		path   string
		pause  time.Duration // in the middle of the body
		status int
	}{
		"slow":                      {"/api/public", 200 * time.Millisecond, http.StatusNoContent},
		"never":                     {"/api/public", time.Minute, http.StatusRequestTimeout},
		"never, and not signed in":  {"/api/mine", time.Minute, http.StatusUnauthorized},
		"never, where nothing is":   {"/api/nothing", time.Minute, http.StatusNotFound},
		"never, outside of the API": {"/nothing", time.Minute, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(4 * time.Second)) // shorter than Huma's own limit
			io.WriteString(conn, "POST "+c.path+" HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 14\r\n\r\n{\"name\"")
			if c.pause < time.Second {
				time.Sleep(c.pause)
				io.WriteString(conn, ":\"Ana\"}")
			}
			res, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatalf("no answer: %v", err)
			}
			res.Body.Close()
			if res.StatusCode != c.status {
				t.Errorf("status = %d, want %d", res.StatusCode, c.status)
			}
		})
	}
}

func TestHealth(t *testing.T) {
	rec := httptest.NewRecorder()
	Health("v1").ServeHTTP(rec, httptest.NewRequest("GET", "/health", nil))

	if got, want := rec.Body.String(), `{"ok":true,"version":"v1"}`+"\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}
