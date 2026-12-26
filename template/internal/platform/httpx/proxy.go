package httpx

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ProxySecretHeader is where the web server in front sends PROXY_SECRET.
const ProxySecretHeader = "X-Proxy-Secret"

// OnlyFromProxy refuses with 403 what does not come through the web server in front,
// which proves itself with the secret. The app listens only on its own computer, but on
// a shared server other customers can call it there too, and make up any
// X-Forwarded-For. So nothing that reads a header may stand before this.
//
// The last value counts, as with X-Forwarded-For: a web server that adds its own instead
// of replacing puts it behind what the caller wrote. /health is free for the scripts that
// start the app, and says nothing that is secret.
func OnlyFromProxy(secret string, l *slog.Logger, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(secret))
	var once sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			ignoreBody(w, r)
			next.ServeHTTP(w, r)
			return
		}
		// Hashes have the same length, so the time says nothing about that of the secret.
		got := sha256.Sum256([]byte(lastValue(r.Header.Values(ProxySecretHeader))))
		if secret == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			// Only once, or anybody on the server could fill the log.
			once.Do(func() {
				l.Error("refused a request without the right " + ProxySecretHeader + "; if the app cannot be opened, the web server in front does not send PROXY_SECRET")
			})
			ignoreBody(w, r)
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "This app only answers through its web server.", http.StatusForbidden)
			return
		}
		r.Header.Del(ProxySecretHeader) // so that nothing behind this can log it
		next.ServeHTTP(w, r)
	})
}

// ignoreBody ends the connection after the answer, if the request has a body. net/http
// would first wait for the body, and one that never comes would hold the connection for
// good: enough of them, and the app could open no more.
func ignoreBody(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength == 0 {
		return
	}
	w.Header().Set("Connection", "close")
	// It fails only where no connection is, as in a test.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now())
}

// lastValue returns the last entry of a header that may come in several lines, or as
// several entries in one line.
func lastValue(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	last := lines[len(lines)-1]
	return strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:])
}
