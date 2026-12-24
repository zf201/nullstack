package customers_test

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// notify is a Notifier made of a function.
type notify func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error

func (f notify) CustomerCreated(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return f(ctx, tx, id)
}

var ignore = notify(func(context.Context, pgx.Tx, uuid.UUID) error { return nil })

func newService(t *testing.T) (*customers.Service, *pgxpool.Pool) {
	t.Helper()
	pool := testkit.Database(t)
	return customers.NewService(pool, ignore), pool
}

func create(t *testing.T, s *customers.Service, name, email string) customers.Customer {
	t.Helper()
	c, err := s.Create(t.Context(), customers.NewCustomer{Name: name, Email: email})
	if err != nil {
		t.Fatalf("create %q, %q: %v", name, email, err)
	}
	return c
}

func list(t *testing.T, s *customers.Service, search, after string) customers.CustomerPage {
	t.Helper()
	page, err := s.List(t.Context(), search, after)
	if err != nil {
		t.Fatalf("list %q after %q: %v", search, after, err)
	}
	return page
}

func names(page customers.CustomerPage) []string {
	var all []string
	for _, c := range page.Items {
		all = append(all, c.Name)
	}
	return all
}

func execute(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM customers").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// wantError checks the kind, code and field of an error made on purpose.
func wantError(t *testing.T, err error, kind apperr.Kind, code, field string) {
	t.Helper()
	e, ok := errors.AsType[*apperr.Error](err)
	if !ok || e.Kind != kind || e.Code != code || e.Field != field {
		t.Errorf("error = %#v, want kind %d, code %q, field %q", err, kind, code, field)
	}
}

func TestCreateCleansInput(t *testing.T) {
	s, _ := newService(t)
	created := create(t, s, "  Ana ", " Ana@Example.COM ")
	if created.Name != "Ana" || created.Email != "ana@example.com" {
		t.Errorf("created %q, %q; want Ana, ana@example.com", created.Name, created.Email)
	}
	if created.CreatedAt.Location() != time.UTC || time.Since(created.CreatedAt).Abs() > time.Minute {
		t.Errorf("CreatedAt = %v, want now in UTC", created.CreatedAt)
	}
	stored, err := s.Get(t.Context(), created.ID)
	if err != nil || stored != created {
		t.Errorf("Get = %+v, %v; want %+v", stored, err, created)
	}
}

// Jobs and imports call the service without HTTP, so it cannot rely on the
// checks there.
func TestCreateRefusesBadInput(t *testing.T) {
	s, pool := newService(t)
	const domain = "@example.com"
	for _, c := range []struct{ name, email, field string }{
		{"   ", "ana" + domain, "name"},
		{strings.Repeat("š", 201), "ana" + domain, "name"},
		{"Ana\nEmail: x" + domain, "ana" + domain, "name"},
		{"Ana\r\nBcc: x" + domain, "ana" + domain, "name"},
		{"Ana\u2028Novak", "ana" + domain, "name"},
		{"Ana\tNovak", "ana" + domain, "name"},
		{"Ana\x1b[2J", "ana" + domain, "name"},
		{"Ana", "", "email"},
		{"Ana", "   ", "email"},
		{"Ana", strings.Repeat("a", 243) + domain, "email"},
		{"Ana", "ana", "email"},
		{"Ana", "Ana <ana" + domain + ">", "email"},
		{"Ana", "ana" + domain + ", boris" + domain, "email"},
		{"Ana", "ana" + domain + "\r\nBcc: boris" + domain, "email"},
	} {
		_, err := s.Create(t.Context(), customers.NewCustomer{Name: c.name, Email: c.email})
		wantError(t, err, apperr.KindInvalid, "invalid", c.field)
	}
	if n := count(t, pool); n != 0 {
		t.Errorf("%d customers stored, want none", n)
	}
	// The longest values that are allowed.
	create(t, s, " "+strings.Repeat("š", 200)+" ", strings.Repeat("a", 242)+domain)
}

func TestCreateDuplicateEmail(t *testing.T) {
	s, pool := newService(t)
	create(t, s, "Ana", "ana@example.com")
	_, err := s.Create(t.Context(), customers.NewCustomer{Name: "Other", Email: "ANA@example.com"})
	wantError(t, err, apperr.KindConflict, "email_taken", "")
	if n := count(t, pool); n != 1 {
		t.Errorf("%d customers stored, want 1", n)
	}
}

func TestOnlyTheEmailIndexMeansEmailTaken(t *testing.T) {
	s, pool := newService(t)
	execute(t, pool, "CREATE UNIQUE INDEX one_name ON customers (name)")
	create(t, s, "Ana", "ana@example.com")
	_, err := s.Create(t.Context(), customers.NewCustomer{Name: "Ana", Email: "other@example.com"})
	if _, expected := errors.AsType[*apperr.Error](err); err == nil || expected {
		t.Errorf("error = %#v, want an unexpected one", err)
	}
}

func TestCreateNotifiesInItsTransaction(t *testing.T) {
	pool := testkit.Database(t)
	var notified uuid.UUID
	s := customers.NewService(pool, notify(func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		notified = id
		var inside bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM customers WHERE id = $1)", id).Scan(&inside); err != nil {
			return err
		}
		if outside := count(t, pool); !inside || outside != 0 {
			t.Errorf("customer visible inside = %t, outside = %d; want only inside", inside, outside)
		}
		return nil
	}))
	if c := create(t, s, "Ana", "ana@example.com"); notified != c.ID {
		t.Errorf("notified about %v, want %v", notified, c.ID)
	}
}

func TestNotifierErrorUndoesCreate(t *testing.T) {
	pool := testkit.Database(t)
	failed := errors.New("no")
	s := customers.NewService(pool, notify(func(context.Context, pgx.Tx, uuid.UUID) error { return failed }))
	_, err := s.Create(t.Context(), customers.NewCustomer{Name: "Ana", Email: "ana@example.com"})
	if !errors.Is(err, failed) {
		t.Errorf("Create = %v, want the notifier's error", err)
	}
	if n := count(t, pool); n != 0 {
		t.Errorf("%d customers stored, want none", n)
	}
}

func TestUnreadableTextIsInvalid(t *testing.T) {
	s, _ := newService(t)
	for _, bad := range []string{"a\x00b", "a\xffb", "a\uFFFDb"} {
		_, err := s.Create(t.Context(), customers.NewCustomer{Name: bad, Email: "ana@example.com"})
		wantError(t, err, apperr.KindInvalid, "invalid", "name")
		_, err = s.Create(t.Context(), customers.NewCustomer{Name: "Ana", Email: bad + "@example.com"})
		wantError(t, err, apperr.KindInvalid, "invalid", "email")
		_, err = s.List(t.Context(), bad, "")
		wantError(t, err, apperr.KindInvalid, "invalid", "search")
	}
}

func TestDatabaseRefusesBadRows(t *testing.T) {
	_, pool := newService(t)
	for name, row := range map[string][2]string{
		"empty name":  {"", "ana@example.com"},
		"long name":   {strings.Repeat("š", 201), "ana@example.com"},
		"empty email": {"Ana", ""},
		"long email":  {"Ana", strings.Repeat("a", 243) + "@example.com"},
	} {
		if _, err := pool.Exec(t.Context(), "INSERT INTO customers (name, email) VALUES ($1, $2)", row[0], row[1]); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	// The longest values that are allowed.
	execute(t, pool, "INSERT INTO customers (name, email) VALUES ($1, $2)", strings.Repeat("š", 200), strings.Repeat("a", 242)+"@example.com")
	if _, err := pool.Exec(t.Context(), "INSERT INTO customers (name, email) SELECT name, upper(email) FROM customers"); err == nil {
		t.Error("the same email in capitals was stored")
	}
}

func TestGetUnknown(t *testing.T) {
	s, _ := newService(t)
	_, err := s.Get(t.Context(), uuid.New())
	wantError(t, err, apperr.KindNotFound, "not_found", "")
}

func TestSearch(t *testing.T) {
	s, _ := newService(t)
	create(t, s, "Ana Novak", "office@example.com")
	create(t, s, "Boris Žagar", "boris@shop.example.com")
	for search, want := range map[string][]string{
		"":         {"Boris Žagar", "Ana Novak"},
		"   ":      {"Boris Žagar", "Ana Novak"},
		"NOVAK":    {"Ana Novak"},
		" novak ":  {"Ana Novak"},
		"a n":      {"Ana Novak"},
		"žAGAR":    {"Boris Žagar"},
		"@SHOP.":   {"Boris Žagar"},
		"nobody":   nil,
		"ana%ovak": nil,
	} {
		if got := names(list(t, s, search, "")); !slices.Equal(got, want) {
			t.Errorf("search %q found %q, want %q", search, got, want)
		}
	}
}

func TestSearchIsLiteral(t *testing.T) {
	s, _ := newService(t)
	create(t, s, "100% Cotton", "cotton@example.com")
	create(t, s, "snake_case", "snake@example.com")
	create(t, s, `back\slash`, "back@example.com")
	create(t, s, "Other", "other@example.com")
	for search, want := range map[string]string{"%": "100% Cotton", "_": "snake_case", `\`: `back\slash`} {
		if got := names(list(t, s, search, "")); !slices.Equal(got, []string{want}) {
			t.Errorf("search %q found %q, want only %q", search, got, want)
		}
	}
}

func TestListNewestFirst(t *testing.T) {
	s, pool := newService(t)
	for _, name := range []string{"middle", "oldest", "newest"} {
		create(t, s, name, name+"@example.com")
	}
	execute(t, pool, "UPDATE customers SET created_at = now() - interval '1 microsecond' WHERE name = 'middle'")
	execute(t, pool, "UPDATE customers SET created_at = now() - interval '1 day' WHERE name = 'oldest'")
	execute(t, pool, "UPDATE customers SET created_at = now() + interval '1 day' WHERE name = 'newest'")
	if got := names(list(t, s, "", "")); !slices.Equal(got, []string{"newest", "middle", "oldest"}) {
		t.Errorf("list = %q, want newest first", got)
	}
}

func TestListPages(t *testing.T) {
	for name, c := range map[string]struct {
		rows  int
		sizes []int
	}{
		"empty":     {0, []int{0}},
		"full page": {settings.PageSize, []int{settings.PageSize}},
		"three":     {2*settings.PageSize + 1, []int{settings.PageSize, settings.PageSize, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			s, pool := newService(t)
			// The microseconds show whether a position keeps the exact time.
			execute(t, pool, `INSERT INTO customers (name, email, created_at)
				SELECT 'Customer ' || n, 'customer' || n || '@example.com', '2026-01-02 03:04:05.123456+00'
				FROM generate_series(1, $1::int) n`, c.rows)
			execute(t, pool, `INSERT INTO customers (name, email, created_at)
				SELECT 'Hidden', n || '@example.com', '2026-01-01' FROM generate_series(1, 2) n`)

			var sizes []int
			seen := map[uuid.UUID]bool{}
			for after := ""; len(sizes) <= len(c.sizes); {
				page := list(t, s, "customer", after)
				sizes = append(sizes, len(page.Items))
				for _, item := range page.Items {
					seen[item.ID] = true
				}
				if after = page.Next; after == "" {
					break
				}
			}
			if !slices.Equal(sizes, c.sizes) || len(seen) != c.rows {
				t.Errorf("page sizes = %v with %d different customers, want %v with %d", sizes, len(seen), c.sizes, c.rows)
			}
		})
	}
}

func TestListRefusesBadPosition(t *testing.T) {
	s, _ := newService(t)
	id := uuid.NewString()
	encode := base64.RawURLEncoding.EncodeToString
	for _, after := range []string{
		"nope", "%%%", " ",
		encode([]byte("2026-01-02T03:04:05Z")),
		encode([]byte("yesterday " + id)),
		encode([]byte("2026-01-02T03:04:05Z not-a-uuid")),
		encode([]byte("294277-01-01T00:00:00Z " + id)), // later than Postgres can hold
		encode([]byte("2026-01-02T03:04:05Z " + id + "\x00")),
	} {
		_, err := s.List(t.Context(), "", after)
		wantError(t, err, apperr.KindInvalid, "invalid", "after")
	}
}
