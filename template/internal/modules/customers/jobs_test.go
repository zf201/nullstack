package customers_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/modules/customers"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/platform/testkit"
)

// send is a mail.Sender made of a function.
type send func(m mail.Message) error

func (f send) Send(_ context.Context, m mail.Message) error { return f(m) }

// newJobs returns a service whose jobs send mail with f once the client starts.
func newJobs(t *testing.T, f send) (*customers.Service, *jobs.Client, *pgxpool.Pool) {
	t.Helper()
	pool := testkit.Database(t)
	registry := jobs.NewRegistry()
	client, err := jobs.New(pool, registry, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s := customers.NewService(pool, customers.NewNotifier(client))
	customers.RegisterJobs(registry, s, f, "app@example.com")
	return s, client, pool
}

// work starts the client and waits until the only job is in the state.
func work(t *testing.T, client *jobs.Client, pool *pgxpool.Pool, want string) {
	t.Helper()
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Stop(ctx); err != nil {
			t.Errorf("Stop = %v", err)
		}
	})
	var state string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := pool.QueryRow(t.Context(), "SELECT state FROM river_job").Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %s, want %s", state, want)
		}
	}
}

func TestCustomerCreatedSendsMail(t *testing.T) {
	sent := make(chan mail.Message, 10)
	s, client, pool := newJobs(t, func(m mail.Message) error { sent <- m; return nil })
	create(t, s, "Ana", "ana@example.com")
	work(t, client, pool, "completed")
	if len(sent) != 1 {
		t.Fatalf("%d messages, want 1", len(sent))
	}
	want := mail.Message{To: "app@example.com", Subject: "New customer: Ana", Text: "Name: Ana\nEmail: ana@example.com\n"}
	if got := <-sent; got != want {
		t.Errorf("message = %+v, want %+v", got, want)
	}
}

func TestRolledBackCreateSendsNothing(t *testing.T) {
	_, client, pool := newJobs(t, nil)
	failed := errors.New("no")
	s := customers.NewService(pool, notify(func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		if err := customers.NewNotifier(client).CustomerCreated(ctx, tx, id); err != nil {
			t.Error(err)
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM river_job").Scan(&n); err != nil || n != 1 {
			t.Errorf("%d jobs in the transaction, %v; want 1", n, err)
		}
		return failed
	}))
	if _, err := s.Create(t.Context(), customers.NewCustomer{Name: "Ana", Email: "ana@example.com"}); !errors.Is(err, failed) {
		t.Errorf("Create = %v, want %v", err, failed)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d jobs, %v; want none", n, err)
	}
}

func TestJobHoldsIDsOnly(t *testing.T) {
	s, _, pool := newJobs(t, nil)
	c := create(t, s, "Ana", "ana@example.com")
	var kind, args string
	if err := pool.QueryRow(t.Context(), "SELECT kind, args::text FROM river_job").Scan(&kind, &args); err != nil {
		t.Fatal(err)
	}
	if want := `{"customerId": "` + c.ID.String() + `"}`; kind != "customers.created" || args != want {
		t.Errorf("job = %s %s, want customers.created %s", kind, args, want)
	}
}

func TestMissingCustomerIsSkipped(t *testing.T) {
	s, client, pool := newJobs(t, func(m mail.Message) error { t.Errorf("sent %+v", m); return nil })
	create(t, s, "Ana", "ana@example.com")
	execute(t, pool, "DELETE FROM customers")
	work(t, client, pool, "completed")
}

func TestUnsentMailIsRetried(t *testing.T) {
	s, client, pool := newJobs(t, func(mail.Message) error { return errors.New("no server") })
	create(t, s, "Ana", "ana@example.com")
	// Later attempts wait long enough for the state to be seen.
	execute(t, pool, "UPDATE river_job SET attempt = 5")
	work(t, client, pool, "retryable")
}
