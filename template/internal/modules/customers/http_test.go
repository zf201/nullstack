package customers_test

import (
	"testing"

	"example.com/app/internal/modules/customers"
)

type body map[string]any

// Rules have their tests in service_test.go. This one follows a customer through
// every operation, as the web app sees it.
func TestHTTP(t *testing.T) {
	api := newRig(t).api(t)
	if got := string(api.Get("/api/customers").Want(200).Body); got != `{"items":[]}`+"\n" {
		t.Errorf("empty list = %s", got)
	}

	var created map[string]string
	api.Post("/api/customers", body{"name": "Ana", "email": "ana@example.com"}).Want(201).JSON(&created)
	// All fields, so that nobody publishes one without noticing.
	if len(created) != 4 || created["name"] != "Ana" || created["email"] != "ana@example.com" || created["createdAt"] == "" {
		t.Errorf("created = %v, want id, name, email and createdAt", created)
	}
	path := "/api/customers/" + created["id"]
	api.Get(path).Want(200)

	var page customers.CustomerPage
	api.Get("/api/customers?search=ana").Want(200).JSON(&page)
	if len(page.Items) != 1 {
		t.Errorf("search found %+v, want Ana", page.Items)
	}
}

func TestHTTPRefusals(t *testing.T) {
	api := newRig(t).api(t)
	api.Get("/api/customers?after=nope").WantInvalid("after")
	api.Post("/api/customers", body{"name": "", "email": "ana@example.com"}).WantInvalid("name")
	api.Post("/api/customers", body{"name": "Ana", "email": "ana"}).WantInvalid("email")
}
