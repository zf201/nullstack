package testkit

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"example.com/app/internal/platform/httpx"
)

func TestClientSendsJSONAndTheUser(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := Authenticator{}.User(r)
		if err != nil {
			t.Error(err)
		}
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"signedIn": user != nil, "type": r.Header.Get("Content-Type"), "body": string(body),
		})
	})
	type answer struct {
		SignedIn   bool
		Type, Body string
	}
	client := Client(t, h)

	var got answer
	client.As(&httpx.User{}).Post("/", map[string]int{"a": 1}).Want(http.StatusCreated).JSON(&got)
	if want := (answer{true, "application/json", `{"a":1}`}); got != want {
		t.Errorf("signed in = %+v, want %+v", got, want)
	}
	got = answer{}
	client.Get("/").JSON(&got)
	if want := (answer{}); got != want {
		t.Errorf("anonymous = %+v, want %+v", got, want)
	}
}
