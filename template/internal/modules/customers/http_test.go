package customers_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"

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

	created := map[string]any{}
	api.Post("/api/customers", body{"name": "Ana", "email": "ana@example.com"}).Want(201).JSON(&created)
	// All fields, so that nobody publishes one without noticing.
	want := body{"id": created["id"], "name": "Ana", "email": "ana@example.com", "status": "lead", "notes": "", "version": 1.0, "createdAt": created["createdAt"]}
	if !maps.Equal(created, want) {
		t.Errorf("created = %v, want %v", created, want)
	}
	path := fmt.Sprint("/api/customers/", created["id"])
	api.Put(path, body{"name": "Eva", "email": "eva@example.com", "status": "active", "version": 1}).Want(200)

	var got customers.Customer
	api.Get(path).Want(200).JSON(&got)
	var page customers.CustomerPage
	api.Get("/api/customers?search=eva&status=active").Want(200).JSON(&page)
	if got.Name != "Eva" || !slices.Equal(page.Items, []customers.Customer{got}) {
		t.Errorf("get = %+v, list = %+v; want Eva in both", got, page.Items)
	}

	api.Delete(path).Want(204)
	api.Get(path).Problem(404)
}

func TestHTTPRefusals(t *testing.T) {
	api := newRig(t).api(t)
	api.Get("/api/customers?after=nope").WantInvalid("after")
	api.Post("/api/customers", body{"name": "", "email": "ana@example.com"}).WantInvalid("name")
	api.Post("/api/customers", body{"name": "Ana", "email": "ana"}).WantInvalid("email")
	api.Put("/api/customers/"+uuid.NewString(), body{"name": "Ana", "email": "ana@example.com", "status": "friend", "version": 1}).WantInvalid("status")
}
