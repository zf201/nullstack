package users_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// from returns a browser in the network of this address.
func (r *rig) from(t *testing.T, ip string) *testkit.APIClient {
	return r.browser(t).With("X-Forwarded-For", ip)
}

func TestMailsPerPerson(t *testing.T) {
	r := newRig(t)
	browser := r.from(t, "203.0.113.7")
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ANA@example.com"}).Want(http.StatusNoContent) // counts too
	for range settings.SignInMailsPerPerson - 1 {
		browser.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	}
	refused := browser.Post("/api/sign-in", body{"email": "ana@example.com"})
	p := refused.Problem(http.StatusTooManyRequests)
	wait, _ := strconv.Atoi(refused.Header.Get("Retry-After"))
	if p.Code != "too_many_requests" || !strings.Contains(p.Title, "You asked for too many codes. Try again in 30 minutes.") || wait < 1790 || wait > 1800 {
		t.Errorf("problem = %+v, Retry-After = %d; want both to say half an hour", p, wait)
	}
	if n := r.count(t, "SELECT count(*) FROM sign_in_requests"); n != settings.SignInMailsPerPerson {
		t.Errorf("%d requests, want none for the refused one", n)
	}
	// Another address, and the same address from elsewhere, still work.
	browser.Post("/api/sign-in", body{"email": "bor@example.com"}).Want(http.StatusNoContent)
	r.from(t, "203.0.113.8").Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)

	// What the caller claims in the header changes nothing.
	r.from(t, "198.51.100.1, 203.0.113.7").Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)

	testkit.Exec(t, r.pool, "UPDATE sign_in_limits SET resets_at = now()")
	browser.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
}

// Nobody can fill the mailbox of somebody else from many networks. What keeps the
// attacker out does not keep out the owner, in a browser where they signed in before.
func TestMailsPerAddress(t *testing.T) {
	r := newRig(t)
	ana := r.signUp(t, "ana")
	ana.Post("/api/sign-out", nil).Want(http.StatusNoContent)
	sent := 0
	for i := range 40 {
		if r.from(t, "2001:db8:0:"+strconv.Itoa(i)+"::1").Post("/api/sign-in", body{"email": "ana@example.com"}).Status == http.StatusNoContent {
			sent++
		}
	}
	if want := settings.SignInMailsPerAddress - 1; sent != want { // one was for signing up
		t.Errorf("%d mails to one address, want %d", sent, want)
	}
	r.browser(t).Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)

	for range settings.SignInMailsPerPerson {
		ana.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	}
	ana.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)
	ana.Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)

	// It is known for this address only.
	r.signUp(t, "eve").Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)
}

func TestMailsPerNetwork(t *testing.T) {
	r := newRig(t)
	for i := range settings.SignInMailsPerNetwork {
		// All of these are one customer of a provider.
		ip := "2001:db8:1:2::" + strconv.Itoa(i)
		r.from(t, ip).Post("/api/sign-in", body{"email": "a" + strconv.Itoa(i) + "@example.com"}).Want(http.StatusNoContent)
	}
	r.from(t, "2001:db8:1:2:ffff::").Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)
	r.from(t, "2001:db8:1:3::").Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
}

func TestMailsAreCountedAtOnce(t *testing.T) {
	r := newRig(t)
	atOnce(30, func(int) { r.from(t, "203.0.113.7").Post("/api/sign-in", body{"email": "ana@example.com"}) })
	if n := r.count(t, "SELECT count(*) FROM sign_in_requests"); n != settings.SignInMailsPerPerson {
		t.Errorf("%d mails, want %d", n, settings.SignInMailsPerPerson)
	}
}
