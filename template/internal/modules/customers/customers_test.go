package customers_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/httpx"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/testkit"
)

// rig is the module with a database of its own.
type rig struct {
	*customers.Service
	pool *pgxpool.Pool
	jobs *jobs.Client
	mail testkit.Outbox
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{pool: testkit.Database(t)}
	r.jobs = testkit.Jobs(t, r.pool)
	r.Service = customers.NewService(r.pool, r.jobs)
	customers.RegisterJobs(r.jobs, r.Service, &r.mail, "app@example.com")
	return r
}

// api returns a client for the module's operations.
func (r *rig) api(t *testing.T) *testkit.APIClient {
	return testkit.API(t, func(a *httpx.API) { customers.RegisterHTTP(a, r.Service) })
}

// create saves a customer, with an email address made of the name.
func (r *rig) create(t *testing.T, name string) customers.Customer {
	t.Helper()
	c, err := r.Create(t.Context(), customers.NewCustomer{Name: name, Email: name + "@example.com"})
	if err != nil {
		t.Fatalf("create %q: %v", name, err)
	}
	return c
}
