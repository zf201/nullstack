package main

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"example.com/app/internal/platform/testkit"
)

// The example in the whole app. These tests go when it does.

func TestHandlerServesCustomers(t *testing.T) {
	h := newTestApp(t, "development", testkit.Database(t))
	client := testkit.Client(t, h)
	client.Post("http://localhost/api/customers", map[string]string{"name": "Ana", "email": "ana@example.com"}).Want(http.StatusCreated)
	if got := client.Get("http://localhost/api/customers").Want(http.StatusOK).Body; !strings.Contains(string(got), "ana@example.com") {
		t.Errorf("list = %s, want the new customer", got)
	}
}

// Mail is not the log: without a mail server it is on the console, also with LOG_FILE.
func TestNewCustomerIsAnnounced(t *testing.T) {
	setEnv(t, "DATABASE_URL", migratedDatabase(t))
	t.Setenv("ENV", "development")
	t.Setenv("LOG_FILE", filepath.Join(t.TempDir(), "app.log"))
	const subject = "Subject: New customer: Ana\n"

	app := startServe(t)
	res, err := http.Post("http://"+app.addr+"/api/customers", "application/json", strings.NewReader(`{"name":"Ana","email":"ana@example.com"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	waitFor(t, "the mail", func() bool { return strings.Contains(app.stdout.String(), subject) })
	app.stop()

	var stdout, stderr testkit.Buffer
	if code := run(t.Context(), []string{"job", "run", "customers.created"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), subject) {
		t.Errorf("job run = %d, %q, %q; want the mail of the newest customer again", code, stdout.String(), stderr.String())
	}
}

func TestRoutesListCustomers(t *testing.T) {
	var out bytes.Buffer
	if err := routes(&out); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(out.String()), " "); !strings.Contains(got, "POST /api/customers create-customer signed in") {
		t.Errorf("routes = %s, want the operation that adds a customer", out.String())
	}
}
