package main

import (
	"net/http/httptest"
	"testing"
)

func TestOnlyDevelopmentSignsEveryoneIn(t *testing.T) {
	for env, signedIn := range map[string]bool{"development": true, "production": false, "test": false, "": false, "Development": false} {
		user, err := authenticator(env).User(httptest.NewRequest("GET", "/", nil))
		if err != nil {
			t.Fatal(err)
		}
		if (user != nil) != signedIn {
			t.Errorf("ENV %q: user = %+v, want signed in = %t", env, user, signedIn)
		}
		if user != nil && (user.Email != "dev@example.com" || user.Role != "admin") {
			t.Errorf("ENV %q: user = %+v, want the development admin", env, user)
		}
	}
}
