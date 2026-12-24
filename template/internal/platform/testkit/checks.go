package testkit

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/apperr"
)

// Exec runs SQL that prepares a test, and stops the test if it fails. Call a table that
// a test makes test_…: a module of the project may have notes or invoices.
func Exec(t testing.TB, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// WantError checks the kind, code and field of an error that a service returned
// on purpose.
func WantError(t testing.TB, err error, kind apperr.Kind, code, field string) {
	t.Helper()
	e, ok := errors.AsType[*apperr.Error](err)
	if !ok || e.Kind != kind || e.Code != code || e.Field != field {
		t.Errorf("error = %#v, want kind %d, code %q, field %q", err, kind, code, field)
	}
}
