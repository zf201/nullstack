package testkit

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// WaitForJob waits until a job is in the state, such as "completed", and returns
// its number of attempts. In a new database the first job has ID 1.
func WaitForJob(t testing.TB, pool *pgxpool.Pool, id int64, state string) (attempts int) {
	t.Helper()
	var current string
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := pool.QueryRow(context.Background(), "SELECT state, attempt FROM river_job WHERE id = $1", id).Scan(&current, &attempts)
		if err != nil {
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
