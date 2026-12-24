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

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

type result struct {
	status int
	err    error
}

// startSlowRequest serves a handler that takes d and returns once a request is inside it.
func startSlowRequest(t *testing.T, ctx context.Context, l *slog.Logger, d time.Duration) (string, <-chan result, <-chan error) {
	t.Helper()
	addr := freeAddr(t)
	started := make(chan struct{})
	served := make(chan error, 1)
	answered := make(chan result, 1)
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		time.Sleep(d)
	})
	go func() { served <- Serve(ctx, addr, h, l) }()
	waitUntilListening(t, addr)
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

func waitUntilListening(t *testing.T, addr string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
	}
	t.Fatal("server never listened on " + addr)
}

func TestServeFinishesOpenRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, answered, served := startSlowRequest(t, ctx, discard, 300*time.Millisecond)

	time.Sleep(50 * time.Millisecond)
	cancel()
	time.Sleep(50 * time.Millisecond)
	if c, err := net.Dial("tcp", addr); err == nil {
		c.Close()
		t.Error("still accepting connections while stopping")
	}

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
	_, answered, served := startSlowRequest(t, ctx, slog.New(slog.NewTextHandler(&logged, nil)), time.Second)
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

func TestServeReportsBusyAddress(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := Serve(context.Background(), l.Addr().String(), http.NotFoundHandler(), discard); err == nil {
		t.Error("Serve = nil, want an error")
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
