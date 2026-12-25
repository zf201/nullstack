package customers_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

func TestCreate(t *testing.T) {
	r := newRig(t)
	created, err := r.Create(t.Context(), customers.NewCustomer{Name: " Ana ", Email: " Ana@Example.com ", Notes: "Likes\nblue. "})
	want := customers.Customer{ID: created.ID, Name: "Ana", Email: "ana@example.com", Status: customers.StatusLead, Notes: "Likes\nblue.", Version: 1, CreatedAt: created.CreatedAt}
	if err != nil || !reflect.DeepEqual(created, want) {
		t.Errorf("Create = %+v, %v; want %+v", created, err, want)
	}
	if created.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt = %v, want it in UTC", created.CreatedAt)
	}
	if got, err := r.Get(t.Context(), created.ID); err != nil || !reflect.DeepEqual(got, created) {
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
		"notes": {Name: "Ana", Email: "ana@example.com", Notes: strings.Repeat("š", 2001)},
	} {
		_, err := r.Create(t.Context(), in)
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", field)
		_, err = r.Update(t.Context(), uuid.New(), customers.CustomerEdit{Name: in.Name, Email: in.Email, Notes: in.Notes, Status: customers.StatusLead})
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", field)
	}
	// The longest texts, which the table must also accept.
	longest := customers.NewCustomer{Name: strings.Repeat("š", 200), Email: strings.Repeat("a", 242) + "@example.com", Notes: strings.Repeat("š", 2000)}
	if _, err := r.Create(t.Context(), longest); err != nil {
		t.Error(err)
	}
}

// The last guard, when code or a person writes to the table without the service.
func TestTableRefusesBadValues(t *testing.T) {
	r := newRig(t)
	r.create(t, "ana")
	for _, change := range []string{
		"name = ''", "name = repeat('š', 201)", "email = ''", "email = repeat('a', 255)", "notes = repeat('š', 2001)", "status = 'friend'",
	} {
		if _, err := r.pool.Exec(t.Context(), "UPDATE customers SET "+change); err == nil {
			t.Errorf("the table accepts %s", change)
		}
	}
}

func TestUnknownCustomer(t *testing.T) {
	r := newRig(t)
	_, err := r.Get(t.Context(), uuid.New())
	testkit.WantError(t, err, apperr.KindNotFound, "not_found", "")
	_, err = r.Update(t.Context(), uuid.New(), edit("ana"))
	testkit.WantError(t, err, apperr.KindNotFound, "not_found", "")
	testkit.WantError(t, r.Delete(t.Context(), uuid.New()), apperr.KindNotFound, "not_found", "")
}

// edit returns a change of a new customer, with an email address made of the name.
func edit(name string) customers.CustomerEdit {
	return customers.CustomerEdit{Name: name, Email: name + "@example.com", Status: customers.StatusActive, Notes: "changed", Version: 1}
}

func TestUpdate(t *testing.T) {
	r := newRig(t)
	ana, boris := r.create(t, "ana"), r.create(t, "boris")
	want := customers.Customer{ID: ana.ID, Name: "eva", Email: "eva@example.com", Status: customers.StatusActive, Notes: "changed", Version: 2, CreatedAt: ana.CreatedAt}
	if got, err := r.Update(t.Context(), ana.ID, edit("eva")); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Update = %+v, %v; want %+v", got, err, want)
	}

	// The second of two people who edit the same version.
	_, err := r.Update(t.Context(), ana.ID, edit("iva"))
	testkit.WantError(t, err, apperr.KindConflict, "customer_changed", "")
	_, err = r.Update(t.Context(), boris.ID, edit("eva"))
	testkit.WantError(t, err, apperr.KindConflict, "email_taken", "")
	for id, want := range map[uuid.UUID]customers.Customer{ana.ID: want, boris.ID: boris} {
		if got, err := r.Get(t.Context(), id); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("after refused changes: %+v, %v; want %+v", got, err, want)
		}
	}
}

func TestDelete(t *testing.T) {
	r := newRig(t)
	ana, boris := r.create(t, "ana"), r.create(t, "boris")
	if err := r.Delete(t.Context(), ana.ID); err != nil {
		t.Error(err)
	}
	_, err := r.Get(t.Context(), ana.ID)
	testkit.WantError(t, err, apperr.KindNotFound, "not_found", "")

	// As a table of another module.
	testkit.Exec(t, r.pool, "CREATE TABLE test_belongings (customer_id uuid REFERENCES customers)")
	testkit.Exec(t, r.pool, "INSERT INTO test_belongings VALUES ($1)", boris.ID)
	testkit.WantError(t, r.Delete(t.Context(), boris.ID), apperr.KindConflict, "customer_in_use", "")
}

func TestList(t *testing.T) {
	r := newRig(t)
	r.create(t, "ana")
	if _, err := r.Update(t.Context(), r.create(t, "boris_1").ID, edit("boris_1")); err != nil {
		t.Fatal(err)
	}
	for filter, want := range map[customers.CustomerFilter][]string{
		{}:                               {"boris_1", "ana"}, // the newest first
		{Search: " ANA "}:                {"ana"},
		{Search: "@example"}:             {"boris_1", "ana"},
		{Search: "_"}:                    {"boris_1"}, // means only itself
		{Status: customers.StatusActive}: {"boris_1"},
		{Status: customers.StatusActive, Search: "ana"}: nil,
	} {
		page, err := r.List(t.Context(), filter, "")
		if got := names(page); err != nil || !slices.Equal(got, want) {
			t.Errorf("%+v finds %q, %v; want %q", filter, got, err, want)
		}
	}
	_, err := r.List(t.Context(), customers.CustomerFilter{}, "nope")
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
	first, err := r.List(t.Context(), customers.CustomerFilter{}, "")
	if err != nil || len(first.Items) != settings.PageSize {
		t.Fatalf("first page has %d customers, %v; want %d", len(first.Items), err, settings.PageSize)
	}
	second, err := r.List(t.Context(), customers.CustomerFilter{}, first.Next)
	if err != nil || len(second.Items) != 1 || second.Next != "" || slices.ContainsFunc(first.Items, func(c customers.Customer) bool { return c.ID == second.Items[0].ID }) {
		t.Errorf("second page = %+v, %v; want only the last customer", second, err)
	}
}
