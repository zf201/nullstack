package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/testkit"
)

type tickArgs struct{}

func (tickArgs) Kind() string { return "test.tick" }

// worker returns one that calls work.
func worker(work func() error) river.Worker[tickArgs] {
	return river.WorkFunc(func(context.Context, *river.Job[tickArgs]) error { return work() })
}

func nothing() error { return nil }

// startAgain starts the jobs that register adds, as an app that was started again
// does, until River has planned them.
func startAgain(t *testing.T, pool *pgxpool.Pool, register func(*jobs.Client)) {
	t.Helper()
	testkit.Exec(t, pool, "DELETE FROM river_job WHERE kind = 'test.mark'") // of the start before
	client := testkit.Jobs(t, pool)
	register(client)
	// River plans the regular jobs together, so when this one is saved, all are.
	planned := make(chan bool, 1)
	jobs.Every(client, time.Second, river.WorkFunc(func(context.Context, *river.Job[markArgs]) error {
		select {
		case planned <- true:
		default:
		}
		return nil
	}))
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	receive(t, planned)
	stop(t, client)
}

type markArgs struct{}

func (markArgs) Kind() string { return "test.mark" }

func ticks(t *testing.T, pool *pgxpool.Pool) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'test.tick'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEveryRunsInEachInterval(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	client := testkit.Jobs(t, pool)
	ran := make(chan time.Time, 100)
	jobs.Every(client, 2*time.Second, worker(func() error { ran <- time.Now(); return nil }))
	start(t, client)
	receive(t, ran)
	if second, third := receive(t, ran), receive(t, ran); third.Sub(second) < time.Second {
		t.Errorf("runs at %v and %v, want one in each interval", second, third)
	}
}

func TestRegularJobsAreNotRepeatedByAStart(t *testing.T) {
	t.Parallel()
	for name, register := range map[string]func(*jobs.Client){
		// Long, so that the next one does not begin during the test.
		"every": func(c *jobs.Client) { jobs.Every(c, 7*24*time.Hour, worker(nothing)) },
		"daily": func(c *jobs.Client) { jobs.Daily(c, "00:00", worker(nothing)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool := testkit.Database(t)
			startAgain(t, pool, register)
			testkit.Exec(t, pool, "UPDATE river_job SET state = 'completed', finalized_at = now()")
			startAgain(t, pool, register)
			// As if its last attempt had failed.
			testkit.Exec(t, pool, "UPDATE river_job SET state = 'discarded', finalized_at = now()")
			startAgain(t, pool, register)
			if n := ticks(t, pool); n != 1 {
				t.Fatalf("%d jobs after three starts, want 1", n)
			}
			// As if the app had not run for the last three times.
			testkit.Exec(t, pool, "UPDATE river_job SET args = '{}', unique_key = NULL WHERE kind = 'test.tick'")
			startAgain(t, pool, register)
			if n := ticks(t, pool); n != 2 {
				t.Errorf("%d jobs after the app was down, want 2: the old one and one for all it missed", n)
			}
		})
	}
}

func TestDailyRunsOnceADayWhenItsTimeChanges(t *testing.T) {
	t.Parallel()
	pool := testkit.Database(t)
	startAgain(t, pool, func(c *jobs.Client) { jobs.Daily(c, "00:00", worker(nothing)) })
	startAgain(t, pool, func(c *jobs.Client) { jobs.Daily(c, "00:01", worker(nothing)) })
	if n := ticks(t, pool); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
}

// The next run of Every does the work, but the one of Daily is far away.
func TestFailedRegularJobs(t *testing.T) {
	t.Parallel()
	fail := worker(func() error { return errors.New("no luck") })
	for state, register := range map[string]func(*jobs.Client){
		"discarded": func(c *jobs.Client) { jobs.Every(c, time.Hour, fail) },
		"retryable": func(c *jobs.Client) { jobs.Daily(c, "07:00", fail) },
	} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			pool := testkit.Database(t)
			client := testkit.Jobs(t, pool)
			register(client)
			start(t, client)
			testkit.WaitForJob(t, pool, 1, state)
		})
	}
}

func TestTimesThatCannotBe(t *testing.T) {
	for name, register := range map[string]func(*jobs.Client){
		"7 am":          func(c *jobs.Client) { jobs.Daily(c, "7 am", worker(nothing)) },
		"24:00":         func(c *jobs.Client) { jobs.Daily(c, "24:00", worker(nothing)) },
		"no interval":   func(c *jobs.Client) { jobs.Every(c, 0, worker(nothing)) },
		"every 30 days": func(c *jobs.Client) { jobs.Every(c, 30*24*time.Hour, worker(nothing)) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was accepted", name)
				}
			}()
			register(nil)
		}()
	}
}
