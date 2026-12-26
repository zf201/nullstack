// Package httpx runs the HTTP server and holds handlers every app needs.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"example.com/app/internal/settings"
)

// shutdownTimeout is a variable so that tests do not have to wait for it.
var shutdownTimeout = settings.ShutdownTimeout

// Serve answers requests on listener until ctx ends. It then stops accepting and
// waits for open requests to finish, cutting off those that take too long.
func Serve(ctx context.Context, listener net.Listener, h http.Handler, l *slog.Logger) error {
	srv := newServer(h, l)

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	l.Info("listening", "addr", listener.Addr().String())

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	l.Info("stopping")
	stop, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := srv.Shutdown(stop)
	if errors.Is(err, context.DeadlineExceeded) {
		// Not a failure: a supervisor would treat a nonzero exit as a crash and
		// delay the restart.
		l.Warn("requests cut off at shutdown")
		return srv.Close()
	}
	return err
}

func newServer(h http.Handler, l *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute, // between two requests on a connection
		// Else net/http answers "OPTIONS *" itself, before OnlyFromProxy sees it.
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     slog.NewLogLogger(l.Handler(), slog.LevelError),
	}
}

// Health reports that the app is up and which version it runs.
func Health(version string) http.Handler {
	body := struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}{true, version}

	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		// A failed write means the client has gone; there is nobody to tell.
		_ = json.NewEncoder(w).Encode(body)
	})
}
