package main

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/app/internal/platform/testkit"
)

func TestOnlyDevelopmentSignsEveryoneIn(t *testing.T) {
	for env, signedIn := range map[string]bool{"development": true, "production": false, "test": false, "": false, "Development": false} {
		user, err := authenticator(env, slog.New(slog.DiscardHandler)).User(httptest.NewRequest("GET", "http://localhost/", nil))
		if err != nil {
			t.Fatal(err)
		}
		if (user != nil) != signedIn {
			t.Errorf("ENV %q: user = %+v, want signed in = %t", env, user, signedIn)
		}
		if user != nil && user.Email != "dev@example.com" {
			t.Errorf("ENV %q: user = %+v, want the development user", env, user)
		}
	}
}

func TestDevelopmentSignsInOnlyOnThisComputer(t *testing.T) {
	for _, c := range []struct {
		host, header string
		signedIn     bool
	}{
		{"localhost", "", true},
		{"LocalHost:5173", "", true},
		{"shop.localhost:8080", "", true},
		{"127.0.0.1", "", true},
		{"127.0.0.1:8080", "", true},
		{"127.1.2.3", "", true},
		{"[::1]", "", true},
		{"[::1]:8080", "", true},
		{"", "", false},
		{"app.example.com", "", false},
		{"localhost.example.com", "", false},
		{"127.0.0.1.example.com:8080", "", false},
		{"notlocalhost", "", false},
		{"app.example.com@localhost", "", false},
		{"localhost:80.example.com", "", false},
		{"10.0.0.5:8080", "", false},
		{"0.0.0.0:8080", "", false},
		{"[2001:db8::1]:8080", "", false},
		{"localhost", "X-Forwarded-For", false},
		{"localhost", "X-Forwarded-Host", false},
		{"localhost", "Forwarded", false},
	} {
		var logged testkit.Buffer
		auth := authenticator("development", slog.New(slog.NewTextHandler(&logged, nil)))
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = c.host
		if c.header != "" {
			r.Header.Set(c.header, "") // a proxy adds it, whatever it holds
		}
		for range 2 {
			if user, err := auth.User(r); err != nil || (user != nil) != c.signedIn {
				t.Errorf("host %q, header %q: user = %+v, %v; want signed in = %t", c.host, c.header, user, err, c.signedIn)
			}
		}
		warnings := 1
		if c.signedIn {
			warnings = 0
		}
		if strings.Count(logged.String(), "level=WARN") != warnings {
			t.Errorf("host %q, header %q: logged %q, want %d warnings for two requests", c.host, c.header, logged.String(), warnings)
		}
		if c.host != "" && c.host != "localhost" && strings.Contains(logged.String(), c.host) {
			t.Errorf("the log shows a value of the request: %s", logged.String())
		}
	}
}
