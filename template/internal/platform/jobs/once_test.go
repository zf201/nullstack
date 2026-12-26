package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/testkit"
)

type otherArgs struct{}

func (otherArgs) Kind() string { return "test.other" }

func wantSaved(t *testing.T, pool *pgxpool.Pool, kind string, want int) {
	t.Helper()
	if got := len(testkit.WaitingJobs(t, pool, kind)); got != want {
		t.Errorf("%d jobs %s wait, want %d", got, kind, want)
	}
}

func TestInsertOnce(t *testing.T) {
	t.Parallel()
	client, pool, _ := newClient(t, func(context.Context) error { return nil })
	jobs.Add(client, river.WorkFunc(func(context.Context, *river.Job[otherArgs]) error { return nil }))
	once := func(key string, args river.JobArgs) {
		t.Helper()
		err := db.InTx(t.Context(), pool, func(tx pgx.Tx) error { return client.InsertOnceTx(t.Context(), tx, key, args) })
		if err != nil {
			t.Fatal(err)
		}
	}

	once("ana:monday", testArgs{Secret: "one"})
	once("ana:monday", testArgs{Secret: "two"}) // the key counts, not the arguments
	wantSaved(t, pool, "test.job", 1)
	once("ana:tuesday", testArgs{})
	once("eva:monday", testArgs{})
	wantSaved(t, pool, "test.job", 3)
	once("ana:monday", otherArgs{}) // another kind has keys of its own
	wantSaved(t, pool, "test.other", 1)

	testkit.Exec(t, pool, "UPDATE river_job SET state = 'completed', finalized_at = now()")
	once("ana:monday", testArgs{})
	wantSaved(t, pool, "test.job", 0)
	testkit.Exec(t, pool, "DELETE FROM river_job")
	once("ana:monday", testArgs{})
	wantSaved(t, pool, "test.job", 0)
}

func TestInsertOnceAfterAFailedTransaction(t *testing.T) {
	t.Parallel()
	client, pool, _ := newClient(t, func(context.Context) error { return nil })
	failed := errors.New("no luck")
	for _, end := range []error{failed, nil} {
		err := db.InTx(t.Context(), pool, func(tx pgx.Tx) error {
			return errors.Join(client.InsertOnceTx(t.Context(), tx, "ana:monday", testArgs{}), end)
		})
		if (err != nil) != (end != nil) {
			t.Fatalf("InTx = %v, want %v", err, end)
		}
	}
	wantSaved(t, pool, "test.job", 1)
}

// The second transaction begins while the first is open, and so cannot see its key.
func TestInsertOnceAtTheSameTime(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(pgx.Tx, context.Context) error{
		"the first is saved":  pgx.Tx.Commit,
		"the first is undone": pgx.Tx.Rollback,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, pool, _ := newClient(t, func(context.Context) error { return nil })
			first, err := pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer first.Rollback(context.Background())
			if err := client.InsertOnceTx(t.Context(), first, "ana:monday", testArgs{}); err != nil {
				t.Fatal(err)
			}
			second := make(chan error, 1)
			go func() {
				second <- db.InTx(t.Context(), pool, func(tx pgx.Tx) error {
					return client.InsertOnceTx(t.Context(), tx, "ana:monday", testArgs{})
				})
			}()
			waitForLock(t, pool)
			if err := end(first, t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := receive(t, second); err != nil {
				t.Fatal(err)
			}
			wantSaved(t, pool, "test.job", 1)
		})
	}
}

// waitForLock waits until a transaction in this database waits for another one.
func waitForLock(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting bool
		err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the second transaction does not wait for the first")
		}
	}
}

func TestOldKeysAreRemoved(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	client := testkit.Jobs(t, pool)
	jobs.RegisterJobs(client)
	testkit.Exec(t, pool, `INSERT INTO job_keys (kind, key, created_at) VALUES
		('test.job', 'old', now() - interval '401 days'), ('test.job', 'of last year', now() - interval '370 days')`)
	testkit.RunJob(t, client, "jobs.remove_old_keys")
	var left string
	if err := pool.QueryRow(t.Context(), "SELECT string_agg(key, ', ') FROM job_keys").Scan(&left); err != nil || left != "of last year" {
		t.Errorf("left = %q, %v; want only the key of last year", left, err)
	}
}
