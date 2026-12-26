package httpx

import (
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
