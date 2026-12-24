package customers_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// newClient returns a client that is signed in, and the database behind it.
func newClient(t *testing.T) (*testkit.APIClient, *pgxpool.Pool) {
	t.Helper()
	s, pool := newService(t)
	mux := http.NewServeMux()
	customers.RegisterHTTP(httpx.NewAPI(mux, "test", nil, testkit.Authenticator{}, slog.New(slog.DiscardHandler)), s)
	return testkit.Client(t, mux).As(&httpx.User{ID: uuid.New(), Email: "ana@example.com"}), pool
}

type body map[string]any

func TestSearchHasALimit(t *testing.T) {
	client, _ := newClient(t)
	client.Get("/api/customers?search=" + strings.Repeat("a", 254)).Want(200)
	p := client.Get("/api/customers?search=" + strings.Repeat("a", 255)).Problem(422)
	if len(p.Errors) != 1 || p.Errors[0] != (httpx.FieldError{Field: "search", Message: "must have at most 254 characters"}) {
		t.Errorf("errors = %+v", p.Errors)
	}
}

// wantField checks that a problem is about one field.
func wantField(t *testing.T, p httpx.Problem, field string) {
	t.Helper()
	if p.Code != "invalid" || len(p.Errors) != 1 || p.Errors[0].Field != field {
		t.Errorf("problem = %+v, want one about %q", p, field)
	}
}

func TestHTTPCreateGetAndList(t *testing.T) {
	client, _ := newClient(t)
	if got := client.Get("/api/customers").Want(200).Body; string(bytes.TrimSpace(got)) != `{"items":[]}` {
		t.Errorf("empty list = %s", got)
	}

	answer := client.Post("/api/customers", body{"name": " Ana ", "email": "Ana@Example.com"}).Want(201)
	var created map[string]string
	answer.JSON(&created)
	if len(created) != 4 || created["name"] != "Ana" || created["email"] != "ana@example.com" || !strings.HasSuffix(created["createdAt"], "Z") {
		t.Errorf("created = %s, want id, name, email and createdAt in UTC", answer.Body)
	}

	if got := client.Get("/api/customers/" + created["id"]).Want(200).Body; !bytes.Equal(got, answer.Body) {
		t.Errorf("get = %s, want %s", got, answer.Body)
	}
	client.Post("/api/customers", body{"name": "Boris", "email": "boris@example.com"}).Want(201)
	var page customers.CustomerPage
	client.Get("/api/customers?search=ANA").Want(200).JSON(&page)
	if got := names(page); len(got) != 1 || got[0] != "Ana" {
		t.Errorf("search found %q, want only Ana", got)
	}
}

func TestHTTPFollowsPages(t *testing.T) {
	client, pool := newClient(t)
	testkit.Exec(t, pool, "INSERT INTO customers (name, email) SELECT 'Customer', n || '@example.com' FROM generate_series(1, $1::int) n", settings.PageSize+1)
	var first, second customers.CustomerPage
	client.Get("/api/customers").Want(200).JSON(&first)
	client.Get("/api/customers?after=" + first.Next).Want(200).JSON(&second)
	if len(second.Items) != 1 || second.Next != "" {
		t.Errorf("second page = %d customers, next %q; want the last one", len(second.Items), second.Next)
	}
}

func TestHTTPRefusals(t *testing.T) {
	client, _ := newClient(t)
	if p := client.Get("/api/customers/" + uuid.NewString()).Problem(404); p.Code != "not_found" {
		t.Errorf("unknown customer: %+v", p)
	}
	wantField(t, client.Get("/api/customers/not-a-uuid").Problem(422), "id")
	wantField(t, client.Get("/api/customers?after=nope").Problem(422), "after")
	wantField(t, client.Get("/api/customers?search=%00").Problem(422), "search")
	wantField(t, client.Get("/api/customers?search=%FF").Problem(422), "search")

	const email = "ana@example.com"
	for _, c := range []struct{ name, email, field string }{
		{"", email, "name"},
		{"   ", email, "name"},
		{"a\x00b", email, "name"},
		{"a\xffb", email, "name"}, // arrives as U+FFFD
		{strings.Repeat("a", 201), email, "name"},
		{"Ana", "ana", "email"},
		{"Ana", "a\x00b@example.com", "email"},
		{"Ana", "a\xffb@example.com", "email"},
		{"Ana", strings.Repeat("a", 250) + "@example.com", "email"},
	} {
		wantField(t, client.Post("/api/customers", body{"name": c.name, "email": c.email}).Problem(422), c.field)
	}

	for want, in := range map[string]body{
		"must not be empty": {"name": "", "email": email},
		"is required":       {"email": email},
	} {
		if p := client.Post("/api/customers", in).Problem(422); len(p.Errors) != 1 || p.Errors[0].Message != want {
			t.Errorf("%v: %+v, want %q", in, p, want)
		}
	}

	client.Post("/api/customers", body{"name": "Ana", "email": email}).Want(201)
	if p := client.Post("/api/customers", body{"name": "Other", "email": strings.ToUpper(email)}).Problem(409); p.Code != "email_taken" {
		t.Errorf("duplicate email: %+v", p)
	}
}

// The web client's types come from this document.
func TestDocument(t *testing.T) {
	api := httpx.NewAPI(http.NewServeMux(), "test", nil, testkit.Authenticator{}, slog.New(slog.DiscardHandler))
	customers.RegisterHTTP(api, customers.NewService(nil, ignore))
	encoded, err := api.OpenAPI()
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Components struct {
			Schemas struct {
				CustomerPage struct {
					Properties struct{ Items struct{ Type any } }
				}
				Customer struct {
					Properties struct{ ID struct{ Type, Format any } }
				}
			}
		}
	}
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	schemas := document.Components.Schemas
	if got := schemas.CustomerPage.Properties.Items.Type; got != "array" {
		t.Errorf("type of items = %v, want array and never null", got)
	}
	if got := schemas.Customer.Properties.ID; got.Type != "string" || got.Format != "uuid" {
		t.Errorf("id = %+v, want a string in the format uuid", got)
	}
}

func TestHTTPNeedsSignIn(t *testing.T) {
	client, _ := newClient(t)
	anonymous := client.As(nil)
	for _, route := range []string{
		"GET /api/customers",
		"POST /api/customers",
		"GET /api/customers/" + uuid.NewString(),
	} {
		method, path, _ := strings.Cut(route, " ")
		if p := anonymous.Do(method, path, nil).Problem(401); p.Code != "unauthenticated" {
			t.Errorf("%s: %+v", route, p)
		}
	}
}
