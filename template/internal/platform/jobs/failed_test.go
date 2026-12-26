package jobs_test

import (
	"testing"
	"time"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/testkit"
)

func TestFailed(t *testing.T) {
	pool := testkit.Database(t)
	testkit.Exec(t, pool, `INSERT INTO river_job (kind, args, max_attempts, attempt, state, attempted_at, finalized_at) VALUES
		('given up', '{}', 3, 3, 'discarded', now() - interval '1 hour', now()),
		('tries again', '{}', 25, 2, 'retryable', now() - interval '23 hours', NULL),
		('given up long ago', '{}', 3, 3, 'discarded', now() - interval '25 hours', now() - interval '25 hours'),
		('worked in the end', '{}', 3, 2, 'completed', now(), now()),
		('waits', '{}', 3, 0, 'available', NULL, NULL)`)
	if n, err := jobs.Failed(t.Context(), pool, 24*time.Hour); err != nil || n != 2 {
		t.Errorf("Failed = %d, %v; want 2", n, err)
	}

	empty, err := db.Open(t.Context(), testkit.EmptyDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	if n, err := jobs.Failed(t.Context(), empty, 24*time.Hour); err != nil || n != 0 {
		t.Errorf("Failed without tables = %d, %v; want 0", n, err)
	}
}
