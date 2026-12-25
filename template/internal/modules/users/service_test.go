package users_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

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
	// They would turn around the text after the name. What scripts need is allowed.
	ana.Put("/api/profile", body{"name": "Ana\u202egpj"}).WantInvalid("name")
	ana.Put("/api/profile", body{"name": "نیم\u200cفاصله"}).Want(http.StatusOK)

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

// Whoever types a right code while the account is deleted elsewhere is told so, and
// neither of the two waits for the other for good.
func TestDeleteAccountWhileSomebodySignsIn(t *testing.T) {
	r := newRig(t)
	for range 10 {
		r.signUp(t, "ana")
		var id uuid.UUID
		if err := r.pool.QueryRow(t.Context(), "SELECT id FROM users").Scan(&id); err != nil {
			t.Fatal(err)
		}
		token, err := r.SignIn(t.Context(), "ana@example.com", users.Origin{Network: "x"})
		if err != nil {
			t.Fatal(err)
		}
		code := r.code(t)
		atOnce(2, func(i int) {
			if i == 0 {
				if err := r.Delete(t.Context(), id); err != nil {
					t.Errorf("delete: %v", err)
				}
			} else if _, err := r.EnterCode(t.Context(), token, code); err != nil && !strings.Contains(err.Error(), "no longer works") {
				t.Errorf("enter code: %v", err)
			}
		})
		testkit.Exec(t, r.pool, "DELETE FROM sign_in_limits")
	}
}
