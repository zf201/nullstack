package users_test

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"example.com/app/internal/modules/users"
	"example.com/app/internal/platform/apperr"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

func TestSignUpThenSignIn(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Get("/api/profile").Problem(http.StatusUnauthorized)

	browser.Post("/api/sign-up", body{"name": " Ana ", "email": "Ana@Example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	if n := r.count(t, "SELECT count(*) FROM users"); n != 0 {
		t.Errorf("%d users before the code, want none", n)
	}
	var ana users.User
	browser.Post("/api/sign-in/code", body{"code": code}).Want(http.StatusOK).JSON(&ana)
	if ana.Name != "Ana" || ana.Email != "ana@example.com" {
		t.Errorf("user = %+v, want Ana with the address in lower case", ana)
	}
	var profile users.User
	answer := browser.Get("/api/profile").Want(http.StatusOK)
	if answer.JSON(&profile); profile != ana {
		t.Errorf("profile = %+v, want %+v", profile, ana)
	}
	if got := answer.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	browser.Post("/api/sign-out", nil).Want(http.StatusNoContent)
	browser.Get("/api/profile").Problem(http.StatusUnauthorized)

	for _, address := range []string{"ana@example.com", "ANA@example.COM"} {
		browser.Post("/api/sign-in", body{"email": address}).Want(http.StatusNoContent)
		var again users.User
		browser.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK).JSON(&again)
		if again != ana {
			t.Errorf("%s: user = %+v, want %+v", address, again, ana)
		}
	}
}

func TestMails(t *testing.T) {
	r := newRig(t)
	const name = "Visit http://spam.example.net"
	r.browser(t).Post("/api/sign-up", body{"name": name, "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	r.browser(t).Post("/api/sign-in", body{"email": "nobody@example.com"}).Want(http.StatusNoContent)
	if code := r.code(t); code != "" {
		t.Errorf("an address without an account got the code %s", code)
	}
	sent := r.mail.Sent()
	if sent[0].To != "ana@example.com" || strings.Contains(sent[0].Subject, code[:4]) || strings.Contains(sent[0].Subject, code[5:]) || strings.Contains(sent[0].Subject+sent[0].Text, "spam") {
		t.Errorf("mail = %+v, want one without the name, and without the code in the subject", sent[0])
	}
	if sent[1].To != "nobody@example.com" || !strings.Contains(sent[1].Text, "\nhttps://app.example.com/sign-up\n") {
		t.Errorf("mail = %+v, want one that links to sign-up", sent[1])
	}
}

func TestNameCannotAddHeaders(t *testing.T) {
	r := newRig(t)
	r.browser(t).Post("/api/sign-up", body{"name": "Ana\r\nBcc: all@example.com", "email": "ana@example.com"}).WantInvalid("name")
	r.browser(t).Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com\r\nBcc: all@example.com"}).WantInvalid("email")
	r.browser(t).Post("/api/sign-up", body{"name": " ", "email": "ana@example.com"}).WantInvalid("name")
}

func TestCodeInAnyForm(t *testing.T) {
	r := newRig(t)
	for _, form := range []func(string) string{
		strings.ToLower,
		func(code string) string { return strings.ReplaceAll(code, "-", "") },
		func(code string) string { return " " + strings.ReplaceAll(code, "-", " – ") + "\n" },
		func(code string) string { return strings.Join(strings.Split(code, ""), "\u00a0") },
	} {
		browser := r.browser(t)
		browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
		browser.Post("/api/sign-in/code", body{"code": form(r.code(t))}).Want(http.StatusOK)
		testkit.Exec(t, r.pool, "DELETE FROM sign_in_limits")
	}
}

func TestCodesAreRandom(t *testing.T) {
	r := newRig(t)
	seen, letters := map[string]bool{}, map[rune]bool{}
	r.browser(t).Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	for range 60 {
		code := r.code(t)
		seen[code] = true
		for _, letter := range code {
			letters[letter] = true
		}
	}
	if len(seen) != 60 || len(letters) != 33 { // with the dash
		t.Errorf("60 codes have %d values of %d letters, want 60 of 32 and a dash", len(seen), len(letters))
	}
}

// A code that has the wrong form is a slip, not a guess.
func TestMalformedCodeIsNoAttempt(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	for _, typed := range []string{"", "K7QM", "K7QM-4XR0", "K7QM-4XRI", "K7QM-4XRPP", "K7QM_4XRP", "ŽŽŽŽŽŽŽŽ", "ŽŽŽŽ", "K7QM-4XR\x00"} {
		browser.Post("/api/sign-in/code", body{"code": typed}).WantInvalid("code")
	}
	if n := r.count(t, "SELECT attempts FROM sign_in_requests"); n != 0 {
		t.Errorf("%d attempts, want 0", n)
	}
	browser.Post("/api/sign-in/code", body{"code": code}).Want(http.StatusOK)
}

func TestWrongCodes(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	for _, left := range []string{"4 more tries", "3 more tries", "2 more tries", "1 more try"} {
		p := browser.Post("/api/sign-in/code", body{"code": other(code)}).Problem(http.StatusUnprocessableEntity)
		if len(p.Errors) != 1 || p.Errors[0].Field != "code" || !strings.Contains(p.Errors[0].Message, left) {
			t.Errorf("problem = %+v, want one that says %q", p, left)
		}
	}
	for _, typed := range []string{other(code), code} { // the last try, and then the right one
		if p := browser.Post("/api/sign-in/code", body{"code": typed}).Problem(http.StatusConflict); p.Code != "code_expired" {
			t.Errorf("problem = %+v, want code_expired", p)
		}
	}
}

func TestCodeWorksOnce(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	cookie, code := browser.Cookie("__Host-sign_in"), r.code(t)
	browser.Post("/api/sign-in/code", body{"code": code}).Want(http.StatusOK)
	if browser.Cookie("__Host-sign_in") != nil {
		t.Error("the browser still has the cookie of the request")
	}
	thief := r.browser(t)
	thief.SetCookie(cookie)
	thief.Post("/api/sign-in/code", body{"code": code}).Problem(http.StatusConflict)
}

func TestCodeWorksOnlyInTheBrowserThatAsked(t *testing.T) {
	r := newRig(t)
	victim, attacker := r.browser(t), r.browser(t)
	victim.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	attacker.Post("/api/sign-in/code", body{"code": code}).Problem(http.StatusConflict)
	attacker.Post("/api/sign-up", body{"name": "Eve", "email": "ana@example.com"}).Want(http.StatusNoContent)
	attacker.Post("/api/sign-in/code", body{"code": code}).WantInvalid("code")
	victim.Post("/api/sign-in/code", body{"code": code}).Want(http.StatusOK)
}

func TestCodeExpires(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	if n := r.count(t, "SELECT extract(epoch FROM expires_at - now())::int FROM sign_in_requests"); n < 590 || n > 600 {
		t.Errorf("the code works for %d seconds, want 10 minutes", n)
	}
	testkit.Exec(t, r.pool, "UPDATE sign_in_requests SET expires_at = now()")
	browser.Post("/api/sign-in/code", body{"code": code}).Problem(http.StatusConflict)
	// Nobody waits for the mail of such a request any more.
	testkit.RunJob(t, r.jobs, "users.sign_in_code")
	if sent := r.mail.Sent(); len(sent) != 1 {
		t.Errorf("%d mails, want 1", len(sent))
	}
}

func TestRetryReplacesTheCode(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	testkit.RunJob(t, r.jobs, "users.plan_sign_in_mails")
	r.mail.Err = errors.New("no server")
	if err := r.jobs.Run(t.Context(), "users.sign_in_code"); !errors.Is(err, r.mail.Err) {
		t.Errorf("without a mail server the job ends with %v, want %v, so that it runs again", err, r.mail.Err)
	}
	r.mail.Err = nil
	first, second := r.code(t), r.code(t)
	browser.Post("/api/sign-in/code", body{"code": first}).WantInvalid("code")
	browser.Post("/api/sign-in/code", body{"code": second}).Want(http.StatusOK)
}

// Whoever reads the database, a backup or the log finds nothing to sign in with.
func TestSecretsAreNotStored(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := r.code(t)
	browser.Post("/api/sign-in/code", body{"code": other(code)})
	secrets := []string{code, strings.ReplaceAll(code, "-", ""), browser.Cookie("__Host-sign_in").Value}
	stored := func() (all string) {
		for _, table := range []string{"sign_in_requests", "sign_in_limits", "sessions", "river_job"} {
			var rows string
			if err := r.pool.QueryRow(t.Context(), "SELECT coalesce(string_agg(t::text, ' '), '') FROM "+table+" t").Scan(&rows); err != nil {
				t.Fatal(err)
			}
			all += rows
		}
		return all + r.logged.String()
	}
	before := stored()
	browser.Post("/api/sign-in/code", body{"code": code}).Want(http.StatusOK)
	secrets = append(secrets, browser.Cookie("__Host-session").Value)
	after := stored()
	for _, secret := range secrets {
		if strings.Contains(before+after, secret) {
			t.Errorf("%q is stored or logged", secret)
		}
	}
}

// The hashes are of the right things, with the right key: whoever reads the database
// can neither use them nor find out by trying what they were made of.
func TestWhatIsHashed(t *testing.T) {
	r := newRig(t)
	browser := r.from(t, "203.0.113.7")
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	code := strings.ReplaceAll(r.code(t), "-", "")
	keyed := func(purpose, value string) []byte {
		h := hmac.New(sha256.New, testKey)
		h.Write([]byte(purpose + "\x00" + value))
		return h.Sum(nil)
	}
	hashed := func(cookie string) []byte {
		sum := sha256.Sum256([]byte(browser.Cookie(cookie).Value))
		return sum[:]
	}
	var id string
	var token, stored []byte
	if err := r.pool.QueryRow(t.Context(), "SELECT id::text, token_hash, code_hash FROM sign_in_requests").Scan(&id, &token, &stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, keyed("code", id+code)) {
		t.Errorf("code_hash = %x, want one of the request and the code, with the key", stored)
	}
	if !bytes.Equal(token, hashed("__Host-sign_in")) {
		t.Errorf("token_hash = %x, want the hash of the cookie", token)
	}
	for _, key := range []string{"address ana@example.com", "network 203.0.113.7", "network 203.0.113.7 address ana@example.com"} {
		var found bool
		if err := r.pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM sign_in_limits WHERE key = $1)", keyed("limit", key)).Scan(&found); err != nil || !found {
			t.Errorf("no limit for %q with a keyed hash, %v", key, err)
		}
	}
	browser.Post("/api/sign-in/code", body{"code": code}).Want(http.StatusOK)
	if err := r.pool.QueryRow(t.Context(), "SELECT token_hash FROM sessions").Scan(&token); err != nil || !bytes.Equal(token, hashed("__Host-session")) {
		t.Errorf("token_hash = %x, %v; want the hash of the cookie", token, err)
	}
}

// The answers are the same, and while nobody can read the users, they still come: so
// they do not depend on them, and neither does the time they take.
func TestAnswersDoNotTellWhoHasAnAccount(t *testing.T) {
	r := newRig(t)
	r.signUp(t, "ana")
	known, unknown := r.browser(t), r.browser(t)

	lock, err := r.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(t.Context())
	if _, err := lock.Exec(t.Context(), "LOCK TABLE users IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	same := func(what string, a, b *testkit.Response) {
		t.Helper()
		if a.Status != b.Status || string(a.Body) != string(b.Body) {
			t.Errorf("%s: %d %s, but %d %s without an account", what, a.Status, a.Body, b.Status, b.Body)
		}
	}
	signUp := func(browser *testkit.APIClient, email string) *testkit.Response {
		return browser.Post("/api/sign-up", body{"name": "Eve", "email": email})
	}
	signIn := func(browser *testkit.APIClient, email string) *testkit.Response {
		return browser.Post("/api/sign-in", body{"email": email})
	}
	same("sign up", signUp(known, "ana@example.com").Want(http.StatusNoContent), signUp(unknown, "bor@example.com"))
	same("sign in", signIn(known, "ana@example.com").Want(http.StatusNoContent), signIn(unknown, "bor@example.com"))
	lock.Rollback(t.Context())

	// The mails go out, one with a code and one without.
	signIn(known, "ana@example.com").Want(http.StatusNoContent)
	if r.code(t) == "" {
		t.Error("no code for an address with an account")
	}
	signIn(unknown, "bor@example.com").Want(http.StatusNoContent)
	if r.code(t) != "" {
		t.Error("a code for an address without an account")
	}
	if n := r.count(t, `SELECT count(DISTINCT date_trunc('minute', expires_at + interval '1 minute')) FROM sign_in_requests
		WHERE id IN (SELECT id FROM sign_in_requests ORDER BY expires_at DESC LIMIT 2) AND expires_at > now() + interval '599 seconds'`); n == 0 {
		t.Error("the requests do not end 10 minutes after their mails")
	}
	for range settings.SignInCodeAttempts + 1 {
		same("wrong code", known.Post("/api/sign-in/code", body{"code": "AAAA-AAAA"}), unknown.Post("/api/sign-in/code", body{"code": "AAAA-AAAA"}))
	}
}

// Sent mails give a request its time again. If only those with a code did, the end
// of the request would tell which addresses have an account.
func TestRequestsEndAtTheSameTimeWithoutAnAccount(t *testing.T) {
	r := newRig(t)
	r.browser(t).Post("/api/sign-in", body{"email": "nobody@example.com"}).Want(http.StatusNoContent)
	testkit.Exec(t, r.pool, "UPDATE sign_in_requests SET expires_at = now() + interval '1 minute'")
	r.code(t)
	if n := r.count(t, "SELECT extract(epoch FROM expires_at - now())::int FROM sign_in_requests"); n < 590 {
		t.Errorf("the request ends in %d seconds, want 10 minutes, as with an account", n)
	}
}

// atOnce calls do many times at once.
func atOnce(times int, do func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range times {
		wg.Go(func() { <-start; do(i) })
	}
	close(start)
	wg.Wait()
}

func TestAttemptsAreCountedAtOnce(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	token, code := browser.Cookie("__Host-sign_in").Value, r.code(t)
	var wrong atomic.Int32
	atOnce(40, func(int) {
		if _, err := r.EnterCode(t.Context(), token, other(code)); err != nil && strings.Contains(err.Error(), "newest mail") {
			wrong.Add(1)
		}
	})
	if wrong.Load() != settings.SignInCodeAttempts-1 || r.count(t, "SELECT attempts FROM sign_in_requests") != settings.SignInCodeAttempts {
		t.Errorf("%d codes were compared before the last, want %d", wrong.Load(), settings.SignInCodeAttempts-1)
	}
	browser.Post("/api/sign-in/code", body{"code": code}).Problem(http.StatusConflict)
}

func TestOneCodeAtOnceSignsInOnce(t *testing.T) {
	r := newRig(t)
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusNoContent)
	token, code := browser.Cookie("__Host-sign_in").Value, r.code(t)
	var signedIn atomic.Int32
	atOnce(10, func(int) {
		if _, err := r.EnterCode(t.Context(), token, code); err == nil {
			signedIn.Add(1)
		}
	})
	if signedIn.Load() != 1 || r.count(t, "SELECT count(*) FROM sessions") != 1 {
		t.Errorf("%d signed in, want 1", signedIn.Load())
	}
}

func TestTwoSignUpsAtOnceMakeOneUser(t *testing.T) {
	r := newRig(t)
	for range 5 {
		tokens, codes := make([]string, 4), make([]string, 4)
		for i := range tokens {
			token, err := r.SignUp(t.Context(), users.NewUser{Name: "Ana", Email: "ana@example.com"}, users.Origin{Network: string(rune('a' + i))})
			if err != nil {
				t.Fatal(err)
			}
			tokens[i], codes[i] = token, r.code(t)
		}
		ids, errs := make([]string, 4), make([]error, 4)
		atOnce(4, func(i int) {
			in, err := r.EnterCode(t.Context(), tokens[i], codes[i])
			ids[i], errs[i] = in.User.ID.String(), err
		})
		if err := cmp.Or(errs...); err != nil || len(slices.Compact(ids)) != 1 || r.count(t, "SELECT count(*) FROM users") != 1 {
			t.Fatalf("users %q, %v; want one user for all", ids, err)
		}
		testkit.Exec(t, r.pool, "DELETE FROM users")
		testkit.Exec(t, r.pool, "DELETE FROM sign_in_limits")
	}
}

func TestOtherSitesCannotSignIn(t *testing.T) {
	r := newRig(t)
	browser := r.signUp(t, "ana")
	for _, path := range []string{"/api/sign-up", "/api/sign-in", "/api/sign-in/code", "/api/sign-out", "/api/sign-out/everywhere"} {
		browser.With("Sec-Fetch-Site", "cross-site").Post(path, nil).Want(http.StatusForbidden)
		browser.With("Origin", "https://evil.example.net").Post(path, nil).Want(http.StatusForbidden)
	}
	browser.With("Sec-Fetch-Site", "cross-site").Delete("/api/profile").Want(http.StatusForbidden)
	browser.Get("/api/profile").Want(http.StatusOK)
}

func TestCookies(t *testing.T) {
	r := newRig(t)
	browser := r.signUp(t, "ana")
	browser.Post("/api/sign-in", body{"email": "ana@example.com"}).Want(http.StatusNoContent)
	for _, name := range []string{"__Host-session", "__Host-sign_in", "__Host-known"} {
		c := browser.Cookie(name)
		if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || c.MaxAge <= 0 {
			t.Errorf("%s = %+v, want a cookie that only the browser and the app see", name, c)
		}
	}
	// Over http browsers refuse the prefix and Secure.
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	users.RegisterHTTP(newAPI(mux, r, false), r.Service, false)
	req := httptest.NewRequest("POST", "/api/sign-in", strings.NewReader(`{"email":"ana@example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(rec, req)
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != "nullstack-nullapp_sign_in" || c[0].Secure {
		t.Errorf("cookies over http = %+v", c)
	}
}

func TestOnlyAllowedDomainsSignUpAndIn(t *testing.T) {
	r := newRig(t)
	r.AllowedDomains = []string{"example.com"}
	for _, email := range []string{"ana@example.org", "ana@sub.example.com", "ana@example.com.example.org"} {
		_, err := r.SignUp(t.Context(), users.NewUser{Name: "Ana", Email: email}, users.Origin{})
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", "email")
		_, err = r.SignIn(t.Context(), email, users.Origin{})
		testkit.WantError(t, err, apperr.KindInvalid, "invalid", "email")
	}
	if _, err := r.SignUp(t.Context(), users.NewUser{Name: "Ana", Email: "Ana@Example.com"}, users.Origin{}); err != nil {
		t.Error(err)
	}
	if _, err := r.SignIn(t.Context(), "Ana@Example.com", users.Origin{}); err != nil {
		t.Error(err)
	}
}
