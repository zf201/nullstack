package users_test

import (
	"net/http"
	"strings"
	"testing"

	"example.com/app/internal/modules/users"
	"example.com/app/internal/platform/testkit"
)

func TestRename(t *testing.T) {
	r := newRig(t)
	ana, bor := r.signUp(t, "ana"), r.signUp(t, "bor")
	var changed users.User
	ana.Put("/api/profile", body{"name": " Ana Novak "}).Want(http.StatusOK).JSON(&changed)
	if changed.Name != "Ana Novak" || changed.Email != "ana@example.com" {
		t.Errorf("user = %+v, want the new name", changed)
	}
	for _, name := range []string{"", " ", "Ana\nNovak", strings.Repeat("a", 101)} {
		ana.Put("/api/profile", body{"name": name}).WantInvalid("name")
	}
	// The address belongs to whoever reads its mail, so it is not changed like this.
	ana.Put("/api/profile", body{"name": "Ana", "email": "bor@example.com"}).Want(http.StatusUnprocessableEntity)

	var other users.User
	if bor.Get("/api/profile").Want(http.StatusOK).JSON(&other); other.Name != "bor" {
		t.Errorf("another user = %+v, want them unchanged", other)
	}
}

func TestDeleteAccount(t *testing.T) {
	r := newRig(t)
	ana, bor := r.signUp(t, "ana"), r.signUp(t, "bor")
	waiting := r.browser(t)
	waiting.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	code, session := r.code(t), ana.Cookie("__Host-session")

	ana.Delete("/api/profile").Want(http.StatusNoContent)
	if ana.Cookie("__Host-session") != nil {
		t.Error("the cookie is still there")
	}
	ana.SetCookie(session)
	ana.Get("/api/profile").Problem(http.StatusUnauthorized)
	waiting.Post("/api/sign-in/code", body{"code": code}).Problem(http.StatusConflict)
	bor.Get("/api/profile").Want(http.StatusOK)
	if n := r.count(t, "SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want only the other one", n)
	}
	r.signUp(t, "ana") // the address is free again
}

// Data that must outlive its user has a foreign key without ON DELETE.
func TestDeleteAccountThatIsInUse(t *testing.T) {
	r := newRig(t)
	ana := r.signUp(t, "ana")
	testkit.Exec(t, r.pool, "CREATE TABLE test_invoices (user_id uuid NOT NULL REFERENCES users)")
	testkit.Exec(t, r.pool, "INSERT INTO test_invoices SELECT id FROM users")
	if p := ana.Delete("/api/profile").Problem(http.StatusConflict); p.Code != "account_in_use" || p.Title != "Test invoices still belong to this account" {
		t.Errorf("problem = %+v, want what is in the way", p)
	}
	ana.Get("/api/profile").Want(http.StatusOK)
}
