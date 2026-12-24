package main

import (
	"net/http"

	"github.com/google/uuid"

	"example.com/app/internal/platform/httpx"
)

// authenticator decides who is signed in. Only development gets a user for free,
// and config.Load allows it only with a BASE_URL on this computer.
func authenticator(env string) httpx.Authenticator {
	if env == "development" {
		return devAuth{}
	}
	return signedOut{}
}

// devAuth signs every request in as the same user.
type devAuth struct{}

func (devAuth) User(*http.Request) (*httpx.User, error) {
	return &httpx.User{
		ID:    uuid.MustParse("00000000-0000-4000-8000-000000000001"),
		Email: "dev@example.com",
	}, nil
}

// signedOut signs nobody in. It stands in until the app has real sign-in.
type signedOut struct{}

func (signedOut) User(*http.Request) (*httpx.User, error) { return nil, nil }
