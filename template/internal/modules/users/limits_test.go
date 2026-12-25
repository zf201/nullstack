package users_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/app/internal/modules/users"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/mail"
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
		if r.from(t, "2001:db8:"+strconv.Itoa(i)+"::1").Post("/api/sign-in", body{"email": "ana@example.com"}).Status == http.StatusNoContent {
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
	ana.Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)
	ana.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)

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
	r.from(t, "2001:db8:2::").Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
}

// What a limit refuses does not use up the next one.
func TestOneAddressDoesNotUseUpTheNetwork(t *testing.T) {
	r := newRig(t)
	for range settings.SignInMailsPerNetwork + 5 {
		r.askFrom(t, "203.0.113.7", "ana@example.com")
	}
	if got := r.askFrom(t, "203.0.113.7", "bor@example.com"); got != http.StatusNoContent { // a colleague
		t.Errorf("another address = %d, want 204", got)
	}
	for range settings.SignInMailsPerPerson {
		if got := r.askFrom(t, "203.0.113.8", "ana@example.com"); got != http.StatusNoContent {
			t.Errorf("the same address from elsewhere = %d, want 204", got)
		}
	}
}

// A customer of a provider can have 65536 IPv6 networks.
func TestManyIPv6NetworksOfOneCustomer(t *testing.T) {
	r := newRig(t)
	sent := func(times int, email func(i int) string) (n int) {
		for i := range times {
			if r.askFrom(t, fmt.Sprintf("2001:db8:1:%x::1", i), email(i)) == http.StatusNoContent {
				n++
			}
		}
		return n
	}
	if n := sent(20, func(int) string { return "ana@example.com" }); n != settings.SignInMailsPerPerson {
		t.Errorf("%d mails to one address, want %d", n, settings.SignInMailsPerPerson)
	}
	want := settings.SignInMailsPerSite - settings.SignInMailsPerPerson
	if n := sent(want+10, func(i int) string { return fmt.Sprintf("a%d@example.com", i) }); n != want {
		t.Errorf("%d more mails, want %d", n, want)
	}
}

// Only the limits know these as one mailbox: an account has the address as it was typed.
func TestSpellingsOfOneMailbox(t *testing.T) {
	r := newRig(t)
	for _, spellings := range [][]string{
		{"ana@example.com", "ana+1@example.com", "ana+2+3@example.com"},
		{"ana.novak@gmail.com", "a.n.a.novak+x@gmail.com", "ananovak@googlemail.com"},
	} {
		for i := range settings.SignInMailsPerPerson {
			if got := r.askFrom(t, "203.0.113.7", spellings[i%3]); got != http.StatusNoContent {
				t.Errorf("%s = %d, want 204", spellings[i%3], got)
			}
		}
		for _, spelling := range spellings {
			if got := r.askFrom(t, "203.0.113.7", spelling); got != http.StatusTooManyRequests {
				t.Errorf("%s = %d, want 429", spelling, got)
			}
		}
	}
	if got := r.askFrom(t, "203.0.113.7", "a.na@example.com"); got != http.StatusNoContent {
		t.Errorf("dots elsewhere = %d, want 204: they can be somebody else", got)
	}
}

// Nobody makes this cookie without the key.
func TestMadeUpKnownBrowser(t *testing.T) {
	r := newRig(t)
	ana := r.signUp(t, "ana")
	real := ana.Cookie("__Host-known").Value
	id, _, _ := strings.Cut(real, ".")
	sum := sha256.Sum256([]byte("browser\x00" + id + " ana@example.com"))
	for i := range settings.SignInMailsPerAddress {
		r.askFrom(t, fmt.Sprintf("203.0.113.%d", i), "ana@example.com")
	}
	for _, value := range []string{"x", ".", id, id + ".", id + "." + base64.RawURLEncoding.EncodeToString(sum[:]), "a" + real} {
		browser := r.browser(t)
		browser.SetCookie(&http.Cookie{Name: "__Host-known", Value: value})
		browser.Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)
	}
	// Whoever uses up a real one keeps out only the browser from which it was copied.
	other := r.signUpAgain(t, ana)
	for range settings.SignInMailsPerPerson {
		ana.Post("/api/sign-in", body{"email": "ana@example.com"})
	}
	ana.Post("/api/sign-in", body{"email": "ana@example.com"}).Problem(http.StatusTooManyRequests)
	other.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
}

// signUpAgain signs the user of a browser in in another one, whatever the limits.
func (r *rig) signUpAgain(t *testing.T, known *testkit.APIClient) *testkit.APIClient {
	t.Helper()
	other := r.browser(t)
	other.SetCookie(known.Cookie("__Host-known"))
	other.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	other.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)
	return other
}

// slowMail is a mail server that takes its time.
type slowMail struct{ mails chan mail.Message }

func (s slowMail) Send(_ context.Context, m mail.Message) error {
	time.Sleep(200 * time.Millisecond)
	s.mails <- m
	return nil
}

// Many who have no account do not keep out those who have one.
func TestFloodOfUnknownAddresses(t *testing.T) {
	r := newRig(t)
	testkit.User(t, r.pool, "Ana")
	sender := slowMail{make(chan mail.Message, 1000)}
	workers := testkit.Jobs(t, r.pool)
	users.RegisterJobs(workers, r.Service, sender, "https://app.example.com", log.New(&r.logged))
	const flood = 600
	for i := range flood {
		email, from := fmt.Sprintf("a%d@example.com", i), users.Origin{Network: fmt.Sprintf("203.0.113.%d", i/20)}
		var err error
		if i%2 == 0 {
			_, err = r.SignIn(t.Context(), email, from)
		} else {
			_, err = r.SignUp(t.Context(), users.NewUser{Name: "Eve", Email: email}, from)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.SignIn(t.Context(), "ana@example.com", users.Origin{Network: "198.51.100.1"}); err != nil {
		t.Fatal(err)
	}
	if err := workers.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer workers.Stop(context.Background())
	late := time.After(20 * time.Second) // all of them would take a minute
	for {
		select {
		case m := <-sender.mails:
			if m.To != "ana@example.com" {
				continue
			}
			if n := r.count(t, "SELECT count(*) FROM river_job WHERE kind = 'users.sign_in_code' AND priority > 1"); n > settings.SignInMailsPerHour {
				t.Errorf("%d mails to addresses without an account, want at most %d", n, settings.SignInMailsPerHour)
			}
			return
		case <-late:
			t.Fatal("no code for an address with an account after 20 seconds")
		}
	}
}

func TestMailsToStrangers(t *testing.T) {
	r := newRig(t)
	testkit.User(t, r.pool, "Ana")
	testkit.Exec(t, r.pool, `INSERT INTO sign_in_requests (token_hash, email, name, expires_at)
		SELECT sha256(n::text::bytea), 'a' || n || '@example.com', nullif('Eve', repeat('Eve', n % 2)), now() + interval '1 minute' FROM generate_series(1, $1::int) n`,
		settings.SignInMailsPerHour+30)
	r.browser(t).Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	for range 10 {
		testkit.RunJob(t, r.jobs, "users.plan_sign_in_mails")
	}
	if n := r.count(t, "SELECT count(*) FROM river_job WHERE kind = 'users.sign_in_code' AND priority > 1"); n != settings.SignInMailsPerHour {
		t.Errorf("%d mails to addresses without an account, want %d", n, settings.SignInMailsPerHour)
	}
	if n := r.count(t, "SELECT count(*) FROM river_job WHERE kind = 'users.sign_in_code' AND priority = 1"); n != 1 {
		t.Errorf("%d mails to the one with an account, want 1", n)
	}
	// Those without a mail wait as long as the others, or it would tell who has an account.
	if n := r.count(t, "SELECT count(*) FROM sign_in_requests WHERE expires_at < now() + interval '9 minutes'"); n != 0 {
		t.Errorf("%d requests end early", n)
	}
	if got := strings.Count(r.logged.String(), "without an account"); got != 1 || strings.Contains(r.logged.String(), "@") {
		t.Errorf("log = %s, want one line about it, without addresses", r.logged.String())
	}
}

// Whoever counts the mails that still go to their own addresses must not learn whether
// the one that they asked for in between has an account.
func TestBudgetDoesNotTellWhoHasAnAccount(t *testing.T) {
	r := newRig(t)
	testkit.User(t, r.pool, "Ana")
	planned := func(email string) (mails int) {
		t.Helper()
		before := r.count(t, "SELECT count(*) FROM river_job WHERE kind = 'users.sign_in_code'")
		if got := r.askFrom(t, "203.0.113.7", email); got != http.StatusNoContent {
			t.Fatalf("%s = %d, want 204", email, got)
		}
		testkit.RunJob(t, r.jobs, "users.plan_sign_in_mails")
		return r.count(t, "SELECT count(*) FROM river_job WHERE kind = 'users.sign_in_code'") - before
	}
	ask := map[string]func(string){
		"sign in":       func(email string) { planned(email) },
		"sign in twice": func(email string) { planned(email); planned(email) },
		"sign up": func(email string) {
			r.browser(t).Post("/api/sign-up", body{"name": "Eve", "email": email}).Want(http.StatusNoContent)
			testkit.RunJob(t, r.jobs, "users.plan_sign_in_mails")
		},
	}
	for name, victim := range ask {
		for left := range 4 { // mails until the budget is used up
			var probes [2]string
			for i, email := range []string{"ana@example.com", "nobody@example.com"} {
				testkit.Exec(t, r.pool, "DELETE FROM sign_in_limits")
				planned("first@example.com") // makes the row of the budget
				testkit.Exec(t, r.pool, "UPDATE sign_in_limits SET used = $1 WHERE key = $2", settings.SignInMailsPerHour-left, budgetKey())
				victim(email)
				for n := range 4 {
					probes[i] += strconv.Itoa(planned(fmt.Sprintf("probe%d@example.com", n)))
				}
			}
			if probes[0] != probes[1] {
				t.Errorf("%s, %d left: the mails after it are %s with an account, and %s without", name, left, probes[0], probes[1])
			}
		}
	}
	// Nobody with an account is refused, however much was sent.
	testkit.Exec(t, r.pool, "UPDATE sign_in_limits SET used = 10000 WHERE key = $1", budgetKey())
	if planned("ana@example.com") != 1 || planned("nobody@example.com") != 0 {
		t.Error("want a mail with an account, and none without")
	}
}

// budgetKey is the row that counts all mails of the app.
func budgetKey() []byte {
	h := hmac.New(sha256.New, testKey)
	h.Write([]byte("limit\x00all"))
	return h.Sum(nil)
}

func TestMailsAreCountedAtOnce(t *testing.T) {
	r := newRig(t)
	atOnce(30, func(int) { r.from(t, "203.0.113.7").Post("/api/sign-in", body{"email": "ana@example.com"}) })
	if n := r.count(t, "SELECT count(*) FROM sign_in_requests"); n != settings.SignInMailsPerPerson {
		t.Errorf("%d mails, want %d", n, settings.SignInMailsPerPerson)
	}
}
