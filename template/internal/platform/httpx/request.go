package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
)

// statusAbandoned is only for the log: nobody is left to receive an answer. It is
// the number nginx uses.
const statusAbandoned = 499

type logKey struct{}

// requestLog returns the logger that adds the request ID to every line.
func requestLog(ctx context.Context) *slog.Logger {
	return ctx.Value(logKey{}).(*slog.Logger)
}

// serve handles every request under /api/, whether or not its route exists.
func (a *API) serve(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	id := uuid.NewString()
	l := a.log.With("requestId", id)
	r = r.WithContext(context.WithValue(r.Context(), logKey{}, l))
	w.Header().Set("X-Request-Id", id)
	w.Header().Set("Cache-Control", "no-store")

	answer := &recorder{ResponseWriter: w}
	handler, pattern := a.routes.Handler(r)
	// The pattern, because the path and the query can hold personal data.
	_, route, _ := strings.Cut(pattern, " ")
	defer func() {
		status := answer.status
		if status == 0 && r.Context().Err() != nil {
			status = statusAbandoned
		}
		l.Info("request", "method", r.Method, "route", route, "status", status, "durationMs", time.Since(start).Milliseconds())
	}()
	defer recoverPanic(answer, l)

	allowed := a.cors.allow(w.Header(), r)
	if allowed && isPreflight(r) {
		answerPreflight(answer)
		return
	}
	if err := a.crossSite.Check(r); err != nil && !allowed {
		p := newProblem(http.StatusForbidden, "Cross-site request refused")
		p.Code = "cross_site"
		writeProblem(answer, p)
		return
	}
	if pattern == "" {
		writeUnmatched(answer, r, handler)
		return
	}
	a.routes.ServeHTTP(answer, r)
}

// abandoned reports whether err only says that the client has gone away. Work
// that was cancelled while the client still waits is a real error.
func abandoned(ctx context.Context, err error) bool {
	return errors.Is(ctx.Err(), context.Canceled) && errors.Is(err, context.Canceled)
}

// recoverPanic is deferred, and turns a panic into a logged 500.
func recoverPanic(answer *recorder, l *slog.Logger) {
	v := recover()
	if v == nil {
		return
	}
	if v != http.ErrAbortHandler { //nolint:errorlint // a panic value, which net/http itself compares like this
		l.Error("panic", "error", fmt.Sprint(v), "stack", string(debug.Stack()))
	}
	if v == http.ErrAbortHandler || answer.status != 0 { //nolint:errorlint // as above
		// Cuts the connection, so that half an answer does not look complete.
		panic(http.ErrAbortHandler)
	}
	writeProblem(answer, newProblem(http.StatusInternalServerError, ""))
}

// writeUnmatched answers as handler, the router's own 404 or 405, would, but
// with a problem as the body.
func writeUnmatched(w http.ResponseWriter, r *http.Request, handler http.Handler) {
	plain := &headerOnly{header: http.Header{}}
	handler.ServeHTTP(plain, r)
	if allow := plain.header.Get("Allow"); allow != "" {
		w.Header().Set("Allow", allow)
	}
	writeProblem(w, newProblem(plain.status, ""))
}

// headerOnly is a response writer that drops the body.
type headerOnly struct {
	header http.Header
	status int
}

func (h *headerOnly) Header() http.Header         { return h.header }
func (h *headerOnly) Write(b []byte) (int, error) { return len(b), nil }
func (h *headerOnly) WriteHeader(status int)      { h.status = status }

// recorder remembers the status for the log. It is 0 until the answer starts.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	if r.status != 0 {
		// Too late to send. Huma still sets this one when the client leaves
		// during the answer.
		if status == statusAbandoned {
			r.status = status
		}
		return
	}
	informational := status < 200 && status != http.StatusSwitchingProtocols
	if !informational {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController and Huma reach the connection.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
