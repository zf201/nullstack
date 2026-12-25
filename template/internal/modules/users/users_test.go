package users_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/users"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/testkit"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

type body = map[string]string

// rig is the module with a database of its own. Unlike in other modules, its browsers
// sign in as people do.
type rig struct {
	*users.Service
	pool    *pgxpool.Pool
	jobs    *jobs.Client
	mail    testkit.Outbox
	handler http.Handler
	logged  testkit.Buffer
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{pool: testkit.Database(t)}
	r.jobs = testkit.Jobs(t, r.pool)
	r.Service = users.NewService(r.pool, r.jobs, testKey)
	users.RegisterJobs(r.jobs, r.Service, &r.mail, "https://app.example.com", log.New(&r.logged))
	mux := http.NewServeMux()
	users.RegisterHTTP(newAPI(mux, r, true), r.Service, true)
	r.handler = mux
	return r
}

func newAPI(mux *http.ServeMux, r *rig, secure bool) *httpx.API {
	return httpx.NewAPI(mux, "test", nil, users.NewAuthenticator(r.pool, secure), log.New(&r.logged))
}

// browser returns a new one, in which nobody is signed in.
func (r *rig) browser(t *testing.T) *testkit.APIClient { return testkit.Client(t, r.handler) }

var codeInMail = regexp.MustCompile(`(?m)^[A-Z2-9]{4}-[A-Z2-9]{4}$`)

// code sends the newest mail that was asked for, and returns its code, or nothing.
func (r *rig) code(t *testing.T) string {
	t.Helper()
	testkit.RunJob(t, r.jobs, "users.plan_sign_in_mails")
	testkit.RunJob(t, r.jobs, "users.sign_in_code")
	sent := r.mail.Sent()
	return codeInMail.FindString(sent[len(sent)-1].Text)
}

// askFrom asks for a code, as many browsers of that network would, and returns the status.
func (r *rig) askFrom(t *testing.T, ip, email string) int {
	return r.browser(t).With("X-Forwarded-For", ip).Post("/api/sign-in", body{"email": email}).Status
}

// signUp makes an account, and returns the browser in which it is signed in.
func (r *rig) signUp(t *testing.T, name string) *testkit.APIClient {
	t.Helper()
	browser := r.browser(t)
	browser.Post("/api/sign-up", body{"name": name, "email": name + "@example.com"}).Want(http.StatusNoContent)
	browser.Post("/api/sign-in/code", body{"code": r.code(t)}).Want(http.StatusOK)
	return browser
}

// count returns the number that the query selects.
func (r *rig) count(t *testing.T, query string) (n int) {
	t.Helper()
	if err := r.pool.QueryRow(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// other returns a code that is not this one.
func other(code string) string {
	if strings.HasPrefix(code, "A") {
		return "B" + code[1:]
	}
	return "A" + code[1:]
}
