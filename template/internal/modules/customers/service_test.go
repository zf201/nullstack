package customers_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

func TestCreate(t *testing.T) {
	r := newRig(t)
	created, err := r.Create(t.Context(), customers.NewCustomer{Name: " Ana ", Email: " Ana@Example.com "})
	if err != nil || created.Name != "Ana" || created.Email != "ana@example.com" {
		t.Errorf("Create = %+v, %v; want it without spaces, and the email in lower case", created, err)
	}
	if got, err := r.Get(t.Context(), created.ID); err != nil || got != created {
		t.Errorf("Get = %+v, %v; want %+v", got, err, created)
	}

	_, err = r.Create(t.Context(), customers.NewCustomer{Name: "Other", Email: "ANA@example.com"})
	testkit.WantError(t, err, apperr.KindConflict, "email_taken", "")
}

// One wrong value for each field: what else is wrong is for the tests of text.
func TestInputIsChecked(t *testing.T) {
	r := newRig(t)
	for field, in := range map[string]customers.NewCustomer{
		"name":  {Name: strings.Repeat("š", 201), Email: "ana@example.com"},
		"email": {Name: "Ana", Email: "ana"},
	} {
		_, err := r.Create(t.Context(), in)
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", field)
	}
	// The longest name, which the table must also accept.
	if _, err := r.Create(t.Context(), customers.NewCustomer{Name: strings.Repeat("š", 200), Email: "ana@example.com"}); err != nil {
		t.Error(err)
	}
}

func TestUnknownCustomer(t *testing.T) {
	r := newRig(t)
	_, err := r.Get(t.Context(), uuid.New())
	testkit.WantError(t, err, apperr.KindNotFound, "not_found", "")
}

func TestList(t *testing.T) {
	r := newRig(t)
	r.create(t, "ana")
	r.create(t, "boris_1")
	for search, want := range map[string][]string{
		"":         {"boris_1", "ana"}, // the newest first
		" ANA ":    {"ana"},
		"@example": {"boris_1", "ana"},
		"_":        {"boris_1"}, // means only itself
		"nobody":   nil,
	} {
		page, err := r.List(t.Context(), search, "")
		if got := names(page); err != nil || !slices.Equal(got, want) {
			t.Errorf("search %q found %q, %v; want %q", search, got, err, want)
		}
	}
	_, err := r.List(t.Context(), "", "nope")
	testkit.WantError(t, err, apperr.KindInvalid, "invalid", "after")
}

func names(page customers.CustomerPage) (names []string) {
	for _, c := range page.Items {
		names = append(names, c.Name)
	}
	return names
}

func TestListInPages(t *testing.T) {
	r := newRig(t)
	// All at the same time, so that only the ID keeps them apart.
	testkit.Exec(t, r.pool, `INSERT INTO customers (name, email)
		SELECT 'Customer', n || '@example.com' FROM generate_series(1, $1::int) n`, settings.PageSize+1)
	first, err := r.List(t.Context(), "", "")
	if err != nil || len(first.Items) != settings.PageSize {
		t.Fatalf("first page has %d customers, %v; want %d", len(first.Items), err, settings.PageSize)
	}
	second, err := r.List(t.Context(), "", first.Next)
	if err != nil || len(second.Items) != 1 || second.Next != "" || slices.Contains(first.Items, second.Items[0]) {
		t.Errorf("second page = %+v, %v; want only the last customer", second, err)
	}
}
