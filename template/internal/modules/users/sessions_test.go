package users_test

import (
	"net/http"
	"testing"

	"example.com/app/internal/platform/testkit"
)

func TestSessionEnds(t *testing.T) {
	r := newRig(t)
	browser := r.signUp(t, "ana")
	for _, c := range []struct {
		age, idle string
		status    int
	}{
		{"0", "0", http.StatusOK},
		{"29 days", "6 days 23 hours", http.StatusOK},
		{"29 days", "7 days", http.StatusUnauthorized},
		{"30 days", "0", http.StatusUnauthorized},
	} {
		testkit.Exec(t, r.pool, "UPDATE sessions SET created_at = now() - $1::text::interval, last_used_at = now() - $2::text::interval", c.age, c.idle)
		browser.Get("/api/profile").Want(c.status)
	}
}

func TestLastUseIsWrittenEveryFewMinutes(t *testing.T) {
	r := newRig(t)
	browser := r.signUp(t, "ana")
	for idle, want := range map[string]int{"4 minutes": 240, "6 minutes": 0} {
		testkit.Exec(t, r.pool, "UPDATE sessions SET last_used_at = now() - $1::text::interval", idle)
		browser.Get("/api/profile").Want(http.StatusOK)
		if n := r.count(t, "SELECT extract(epoch FROM now() - last_used_at)::int FROM sessions"); n < want || n > want+20 {
			t.Errorf("after %s, the last use was %d seconds ago, want %d", idle, n, want)
		}
	}
}

// A session that an attacker put into the browser before is not the one after it.
func TestSignInMakesANewSession(t *testing.T) {
	r := newRig(t)
	browser := r.signUp(t, "ana")
	before := browser.Cookie("__Host-session")
	browser.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	browser.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)
	if browser.Cookie("__Host-session").Value == before.Value {
		t.Error("the session is still the same")
	}
	old := r.browser(t)
	old.SetCookie(before)
	old.Get("/api/profile").Problem(http.StatusUnauthorized)

	made := r.browser(t)
	made.SetCookie(&http.Cookie{Name: "__Host-session", Value: "chosen-by-somebody"})
	made.Get("/api/profile").Problem(http.StatusUnauthorized)
}

func TestSignOut(t *testing.T) {
	r := newRig(t)
	here := r.signUp(t, "ana")
	there := r.browser(t)
	there.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	there.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)
	bor := r.signUp(t, "bor")

	kept := here.Cookie("__Host-session")
	here.Post("/api/sign-out", nil).Want(http.StatusNoContent)
	if here.Cookie("__Host-session") != nil {
		t.Error("the cookie is still there")
	}
	here.SetCookie(kept) // as somebody who has copied it
	here.Get("/api/profile").Problem(http.StatusUnauthorized)
	there.Get("/api/profile").Want(http.StatusOK)

	here.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	here.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)
	here.Post("/api/sign-out/everywhere", nil).Want(http.StatusNoContent)
	there.Get("/api/profile").Problem(http.StatusUnauthorized)
	bor.Get("/api/profile").Want(http.StatusOK)
}

func TestExpiredIsRemoved(t *testing.T) {
	r := newRig(t)
	r.signUp(t, "ana")
	kept := r.signUp(t, "bor")
	kept.Post("/api/sign-in", body{"email": "bor@example.com"}).Want(http.StatusNoContent)
	testkit.Exec(t, r.pool, `UPDATE sessions SET last_used_at = now() - interval '7 days' FROM users WHERE users.id = user_id AND name = 'ana'`)
	testkit.Exec(t, r.pool, `INSERT INTO sessions (token_hash, user_id, created_at) SELECT 'old', id, now() - interval '30 days' FROM users WHERE name = 'bor'`)
	testkit.Exec(t, r.pool, `INSERT INTO sign_in_requests (token_hash, email, expires_at) VALUES ('old', 'ana@example.com', now())`)
	testkit.Exec(t, r.pool, `INSERT INTO sign_in_limits (key, used, resets_at) VALUES ('old', 1, now())`)
	limits := r.count(t, "SELECT count(*) FROM sign_in_limits")
	testkit.RunJob(t, r.jobs, "users.remove_expired")
	for table, want := range map[string]int{"sessions": 1, "sign_in_requests": 1, "sign_in_limits": limits - 1} {
		if n := r.count(t, "SELECT count(*) FROM "+table); n != want {
			t.Errorf("%d rows in %s, want %d", n, table, want)
		}
	}
	kept.Get("/api/profile").Want(http.StatusOK)
}
