package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

type testArgs struct {
	Secret string `json:"secret"`
}

func (testArgs) Kind() string { return "test.job" }

// newClient returns a client whose only worker calls work.
func newClient(t *testing.T, work func(context.Context) error) (*jobs.Client, *pgxpool.Pool, *testkit.Buffer) {
	t.Helper()
	pool := testkit.Database(t)
	var logged testkit.Buffer
	registry := jobs.NewRegistry()
	client, err := jobs.New(pool, registry, log.New(&logged))
	if err != nil {
		t.Fatal(err)
	}
	// Added after New, as the app does.
	jobs.Add(registry, river.WorkFunc(func(ctx context.Context, _ *river.Job[testArgs]) error { return work(ctx) }))
	return client, pool, &logged
}

func insert(t *testing.T, c *jobs.Client, pool *pgxpool.Pool) {
	t.Helper()
	err := db.InTx(t.Context(), pool, func(tx pgx.Tx) error { return c.InsertTx(t.Context(), tx, testArgs{Secret: "s3cret"}) })
	if err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, c *jobs.Client) {
	t.Helper()
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(t, c) })
}

func stop(t *testing.T, c *jobs.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Stop(ctx); err != nil {
		t.Errorf("Stop = %v", err)
	}
}

func receive[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("the job did not get there")
		panic("unreachable")
	}
}

func TestJobRunsQuietly(t *testing.T) {
	deadlines := make(chan time.Time, 1)
	client, pool, logged := newClient(t, func(ctx context.Context) error {
		deadline, _ := ctx.Deadline()
		deadlines <- deadline
		return nil
	})
	start(t, client)
	insert(t, client, pool)
	if left := time.Until(receive(t, deadlines)); left > settings.JobTimeout || left < settings.JobTimeout-5*time.Second {
		t.Errorf("the job had %v, want %v", left, settings.JobTimeout)
	}
	testkit.WaitForJob(t, pool, 1, "completed")
	stop(t, client)
	if logged.String() != "" {
		t.Errorf("a job that went well logged %s", logged)
	}
}

func TestJobsWaitForStart(t *testing.T) {
	ran := make(chan bool, 1)
	client, pool, _ := newClient(t, func(context.Context) error { ran <- true; return nil })
	insert(t, client, pool)
	stop(t, client) // nothing to stop
	testkit.WaitForJob(t, pool, 1, "available")
	start(t, client)
	receive(t, ran)
}

// A project may have no jobs at all.
func TestStartWithoutWorkers(t *testing.T) {
	client, err := jobs.New(testkit.Database(t), jobs.NewRegistry(), log.New(&testkit.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	start(t, client)
}

func TestJobOfACrashedAppRunsAgain(t *testing.T) {
	client, pool, _ := newClient(t, func(context.Context) error { return nil })
	insert(t, client, pool)
	insert(t, client, pool)
	// The first began too long ago to be still running. The second may be
	// running in another instance, close to its time limit.
	for id, age := range map[int]time.Duration{1: settings.JobRescueAfter + time.Second, 2: settings.JobTimeout} {
		_, err := pool.Exec(t.Context(), "UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() - $2::interval WHERE id = $1", id, age)
		if err != nil {
			t.Fatal(err)
		}
	}
	start(t, client)
	if attempts := testkit.WaitForJob(t, pool, 1, "completed"); attempts != 2 {
		t.Errorf("attempts = %d, want 2", attempts)
	}
	if attempts := testkit.WaitForJob(t, pool, 2, "running"); attempts != 1 {
		t.Errorf("the job that may still run has %d attempts, want 1", attempts)
	}
}

func TestInsertNeedsAWorker(t *testing.T) {
	pool := testkit.Database(t)
	client, err := jobs.New(pool, jobs.NewRegistry(), log.New(&testkit.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	err = db.InTx(t.Context(), pool, func(tx pgx.Tx) error { return client.InsertTx(t.Context(), tx, testArgs{}) })
	if err == nil || !strings.Contains(err.Error(), "test.job") {
		t.Errorf("InsertTx = %v, want an error that names the kind", err)
	}
}

func TestFailingJobIsLogged(t *testing.T) {
	for name, work := range map[string]func(context.Context) error{
		"error": func(context.Context) error { return errors.New("no luck for ana@example.com") },
		"panic": func(context.Context) error { panic("no luck for ana@example.com") },
	} {
		t.Run(name, func(t *testing.T) {
			client, pool, logged := newClient(t, work)
			insert(t, client, pool)
			// So that there is one attempt and not a second one soon after.
			if _, err := pool.Exec(t.Context(), "UPDATE river_job SET max_attempts = 1"); err != nil {
				t.Fatal(err)
			}
			start(t, client)
			testkit.WaitForJob(t, pool, 1, "discarded")
			stop(t, client)

			var entries []map[string]any
			for line := range strings.Lines(logged.String()) {
				var entry map[string]any
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatal(err)
				}
				if entry["msg"] == "job failed" {
					entries = append(entries, entry)
				}
			}
			if len(entries) != 1 {
				t.Fatalf("log = %s, want one failed job", logged)
			}
			e := entries[0]
			if e["level"] != "ERROR" || e["kind"] != "test.job" || e["jobId"] != 1.0 || e["attempt"] != 1.0 || e["error"] != "no luck for an***@example.com" {
				t.Errorf("entry = %v, want the kind, ID, attempt and masked error", e)
			}
			if trace, _ := e["trace"].(string); name == "panic" && !strings.Contains(trace, "TestFailingJobIsLogged") {
				t.Errorf("trace = %s, want the place of the panic", trace)
			}
			if strings.Contains(logged.String(), "s3cret") {
				t.Errorf("the log shows the arguments: %s", logged)
			}
			// The database and its backups keep the error too.
			var stored string
			if err := pool.QueryRow(t.Context(), "SELECT errors::text FROM river_job").Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(stored, "no luck for an***@example.com") || strings.Contains(stored, "ana@example.com") {
				t.Errorf("stored errors = %s, want the masked error", stored)
			}
		})
	}
}

func TestStopLetsJobsFinish(t *testing.T) {
	started := make(chan bool, 1)
	client, pool, logged := newClient(t, func(ctx context.Context) error {
		started <- true
		select {
		case <-time.After(300 * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	// The app is told to stop by the end of this context.
	ctx, cancel := context.WithCancel(t.Context())
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	insert(t, client, pool)
	receive(t, started)
	cancel()
	stop(t, client)
	testkit.WaitForJob(t, pool, 1, "completed")
	if logged.String() != "" {
		t.Errorf("a normal stop logged %s", logged)
	}
}

func TestStopInterruptsSlowJobs(t *testing.T) {
	started := make(chan bool, 1)
	client, pool, logged := newClient(t, func(ctx context.Context) error {
		started <- true
		<-ctx.Done()
		return ctx.Err()
	})
	start(t, client)
	insert(t, client, pool)
	receive(t, started)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := client.Stop(ctx); err != nil {
		t.Errorf("Stop = %v, want nil once the job has ended", err)
	}
	if attempt := testkit.WaitForJob(t, pool, 1, "available"); attempt != 0 {
		t.Errorf("attempt = %d, want 0: being interrupted is not a failure", attempt)
	}
	if !strings.Contains(logged.String(), `"msg":"jobs interrupted at shutdown"`) || strings.Contains(logged.String(), "ERROR") {
		t.Errorf("log = %s, want only that jobs were interrupted", logged)
	}
}

func TestStopDoesNotWaitForever(t *testing.T) {
	started, release := make(chan bool, 1), make(chan bool)
	client, pool, _ := newClient(t, func(context.Context) error {
		started <- true
		<-release
		return nil
	})
	start(t, client)
	insert(t, client, pool)
	receive(t, started)
	defer close(release)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	begun := time.Now()
	if err := client.Stop(ctx); err == nil {
		t.Error("Stop = nil while a job still runs")
	}
	if took := time.Since(begun); took > 4*time.Second {
		t.Errorf("Stop took %v", took)
	}
}

type tickArgs struct{}

func (tickArgs) Kind() string { return "test.tick" }

func TestPeriodicJobRunsAtStartAndAtEachInterval(t *testing.T) {
	pool := testkit.Database(t)
	var logged testkit.Buffer
	registry := jobs.NewRegistry()
	client, err := jobs.New(pool, registry, log.New(&logged))
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan bool, 100)
	// Added after New, as the app does, and the only worker: Start must not skip it.
	jobs.Every(registry, 2*time.Second, river.WorkFunc(func(context.Context, *river.Job[tickArgs]) error { ran <- true; return nil }))

	var saved int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&saved); err != nil || saved != 0 {
		t.Fatalf("%d jobs before Start, %v; want none", saved, err)
	}
	start(t, client)
	begun := time.Now()
	receive(t, ran)
	receive(t, ran)
	if took := time.Since(begun); took < time.Second {
		t.Errorf("two runs within %v, want one per interval", took)
	}
	stop(t, client)
	if logged.String() != "" {
		t.Errorf("periodic jobs that went well logged %s", &logged)
	}
}

// The next run does the work, so a failed one is not tried again.
func TestPeriodicJobIsNotRetried(t *testing.T) {
	pool := testkit.Database(t)
	registry := jobs.NewRegistry()
	client, err := jobs.New(pool, registry, log.New(&testkit.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	jobs.Every(registry, time.Hour, river.WorkFunc(func(context.Context, *river.Job[tickArgs]) error { return errors.New("no luck") }))
	start(t, client)
	waitForFirstJob(t, pool)
	testkit.WaitForJob(t, pool, 1, "discarded")
}

func waitForFirstJob(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var n int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no job was saved")
		}
	}
}
