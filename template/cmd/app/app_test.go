package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/app/internal/platform/config"
)

func TestHandlerAnswersHealth(t *testing.T) {
	h := newHandler("v1")
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/health", http.StatusOK},
		{"POST", "/health", http.StatusMethodNotAllowed},
		{"GET", "/nope", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.status {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, rec.Code, c.status)
		}
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"serve", "extra"}} {
		var stderr bytes.Buffer
		code := run(context.Background(), args, &bytes.Buffer{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "serve") {
			t.Errorf("run(%q) = %d, %q; want 2 and the valid commands", args, code, stderr.String())
		}
	}
}

func TestRunServeExitsZeroWhenCancelled(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	l.Close()

	t.Chdir(t.TempDir()) // keeps a developer's .env out of the test
	for name, value := range map[string]string{
		"ENV":          "test",
		"PORT":         port,
		"DATABASE_URL": "postgres://app:app@127.0.0.1:55432/app",
		"BASE_URL":     "http://" + addr,
		"MAIL_FROM":    "app@example.com",
	} {
		t.Setenv(name, value)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	exited := make(chan int, 1)
	go func() { exited <- run(ctx, []string{"serve"}, io.Discard, &stderr) }()

	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("serve never listened on " + addr)
		}
	}
	cancel()

	select {
	case code := <-exited:
		if code != 0 {
			t.Errorf("run = %d, %q; want 0", code, stderr.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestEnvironmentWinsOverDotEnv(t *testing.T) {
	t.Setenv("APP_TEST_SET", "real")
	t.Setenv("APP_TEST_EMPTY", "")
	getenv := withFallback(map[string]string{"APP_TEST_SET": "file", "APP_TEST_EMPTY": "file", "APP_TEST_UNSET": "file"})

	for name, want := range map[string]string{"APP_TEST_SET": "real", "APP_TEST_EMPTY": "", "APP_TEST_UNSET": "file"} {
		if got := getenv(name); got != want {
			t.Errorf("getenv(%s) = %q, want %q", name, got, want)
		}
	}
}

func TestExampleSettingsAreValid(t *testing.T) {
	example, err := config.ReadDotEnv("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(func(k string) string { return example[k] }); err != nil {
		t.Error(err)
	}
}
