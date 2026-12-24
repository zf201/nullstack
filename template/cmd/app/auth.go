package main

import (
	"log/slog"
	"net/http"
	"sync"

	"github.com/google/uuid"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/httpx"
)

// authenticator decides who is signed in. Only development gets a user for free,
// and config.Load allows it only with a BASE_URL on this computer.
func authenticator(env string, l *slog.Logger) httpx.Authenticator {
	if env == "development" {
		return &devAuth{log: l}
	}
	return signedOut{}
}

// devAuth signs every request from this computer in as the same user.
type devAuth struct {
	log  *slog.Logger
	warn sync.Once
}

func (a *devAuth) User(r *http.Request) (*httpx.User, error) {
	if !fromThisComputer(r) {
		a.warn.Do(func() {
			a.log.Warn("nobody is signed in: ENV=development signs in only requests to localhost or a loopback address, without a proxy that adds X-Forwarded-For, X-Forwarded-Host or Forwarded; this is logged once")
		})
		return nil, nil
	}
	return &httpx.User{
		ID:    uuid.MustParse("00000000-0000-4000-8000-000000000001"),
		Email: "dev@example.com",
	}, nil
}

// fromThisComputer finds out a server that runs with ENV=development by mistake:
// the proxy in front of it passes on the real host, or adds one of these headers.
// The host also gives away a site that made its own name lead to this computer
// (DNS rebinding) to use the API through the developer's browser.
func fromThisComputer(r *http.Request) bool {
	for _, header := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded"} {
		if len(r.Header.Values(header)) > 0 {
			return false
		}
	}
	return config.IsLocalHost(r.Host)
}

// signedOut signs nobody in. It stands in until the app has real sign-in.
type signedOut struct{}

func (signedOut) User(*http.Request) (*httpx.User, error) { return nil, nil }
