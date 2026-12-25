package testkit

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/jobs"
)

// Jobs returns a client for the jobs of a test. It saves them, but works them only
// after its Start; to test what a job does, use RunJob.
func Jobs(t testing.TB, pool *pgxpool.Pool) *jobs.Client {
	t.Helper()
	client, err := jobs.New(pool, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// RunJob works a job of this kind now: the newest that was saved, or a regular one.
// The test stops if the job fails; to test that, call the client's Run.
func RunJob(t testing.TB, client *jobs.Client, kind string) {
	t.Helper()
	if err := client.Run(context.Background(), kind); err != nil {
		t.Fatalf("job %s: %v", kind, err)
	}
}

// WaitingJobs returns the data of the jobs of this kind that are saved and not done,
// the oldest first, for the test of what saves them. IDs in it are strings.
func WaitingJobs(t testing.TB, pool *pgxpool.Pool, kind string) []map[string]any {
	t.Helper()
	rows, err := pool.Query(context.Background(), "SELECT args FROM river_job WHERE kind = $1 AND finalized_at IS NULL ORDER BY id", kind)
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowTo[map[string]any])
	if err != nil {
		t.Fatal(err)
	}
	return waiting
}

// WaitForJob waits until a job is saved and in the state, such as "completed", and
// returns its number of attempts. In a new database the first job has ID 1.
func WaitForJob(t testing.TB, pool *pgxpool.Pool, id int64, state string) (attempts int) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		current := "not saved"
		err := pool.QueryRow(context.Background(), "SELECT state, attempt FROM river_job WHERE id = $1", id).Scan(&current, &attempts)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("job %d: %v", id, err)
		}
		if current == state {
			return attempts
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %d is %s, want %s", id, current, state)
		}
	}
}
