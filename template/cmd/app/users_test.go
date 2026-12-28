package main

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"strings"
	"testing"

	"example.com/app/internal/settings"
)

// browser calls a running app, and keeps its cookies.
type browser struct {
	http.Client
	app serving
}

// addressOf returns an address that can sign up, whatever settings.AllowedEmailDomains says.
func addressOf(name string) string {
	domain := "example.com"
	if len(settings.AllowedEmailDomains) > 0 {
		domain = settings.AllowedEmailDomains[0]
	}
	return strings.ToLower(name) + "@" + domain
}

// signUp makes an account as a person does, with the code from the printed mail.
func (s serving) signUp(t *testing.T, name string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{http.Client{Jar: jar}, s}
	email := addressOf(name)
	b.call(t, "POST", "/api/sign-up", `{"name":"`+name+`","email":"`+email+`"}`, http.StatusNoContent)
	mail := regexp.MustCompile(`To: ` + regexp.QuoteMeta(email) + `\n[^-]*\n([A-Z2-9]{4}-[A-Z2-9]{4})\n`)
	var code []string
	waitFor(t, "the mail with the code", func() bool {
		code = mail.FindStringSubmatch(s.stdout.String())
		return code != nil
	})
	b.call(t, "POST", "/api/sign-in/code", `{"code":"`+code[1]+`"}`, http.StatusOK)
	return b
}

// call returns the body of the answer, and stops the test at another status.
func (b *browser) call(t *testing.T, method, path, body string, status int) string {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, "http://"+b.app.addr+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := b.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		t.Fatalf("%s %s = %d %s, %v; want %d", method, path, res.StatusCode, answer, err, status)
	}
	return string(answer)
}

func TestSessionOutlivesARestart(t *testing.T) {
	setEnv(t, "DATABASE_URL", migratedDatabase(t))
	t.Setenv("ENV", "development") // which signs nobody in by itself
	first := startServe(t)
	(&browser{app: first}).call(t, "GET", "/api/profile", "", http.StatusUnauthorized)
	ana := first.signUp(t, "Ana")
	first.stop()

	second := startServe(t)
	ana.app = second // cookies do not depend on the port
	if got := ana.call(t, "GET", "/api/profile", "", http.StatusOK); !strings.Contains(got, addressOf("Ana")) {
		t.Errorf("profile = %s, want Ana", got)
	}
	second.stop()
}

// The cookies have the names of https exactly if people reach the app over it.
func TestCookiesFollowTheAddress(t *testing.T) {
	for address, name := range map[string]string{"https://app.localhost": "__Host-sign_in", "http://127.0.0.1:5173": "nullstack-nullapp_sign_in"} {
		setEnv(t, "DATABASE_URL", migratedDatabase(t))
		t.Setenv("BASE_URL", address)
		app := startServe(t, "--no-jobs")
		res, err := http.Post("http://"+app.addr+"/api/sign-in", "application/json", strings.NewReader(`{"email":"`+addressOf("Ana")+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if c := res.Cookies(); len(c) != 1 || c[0].Name != name {
			t.Errorf("%s: cookies = %v, want %s", address, c, name)
		}
		app.stop()
	}
}
