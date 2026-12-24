package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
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

// buffer is a log that jobs write while the test reads.
type buffer struct {
	mu      sync.Mutex
	content bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.String()
}

// newClient returns a client whose only worker calls work.
func newClient(t *testing.T, work func(context.Context) error) (*jobs.Client, *pgxpool.Pool, *buffer) {
	t.Helper()
	pool := testkit.Database(t)
	var logged buffer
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

// waitForState waits until the only job is in the state, and returns its number
// of attempts.
func waitForState(t *testing.T, pool *pgxpool.Pool, want string) int {
	t.Helper()
	var state string
	var attempt int
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err := pool.QueryRow(t.Context(), "SELECT state, attempt FROM river_job").Scan(&state, &attempt); err != nil {
			t.Fatal(err)
		}
		if state == want {
			return attempt
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %s, want %s", state, want)
		}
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
	waitForState(t, pool, "completed")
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
	waitForState(t, pool, "available")
	start(t, client)
	receive(t, ran)
}

func TestInsertNeedsAWorker(t *testing.T) {
	pool := testkit.Database(t)
	client, err := jobs.New(pool, jobs.NewRegistry(), log.New(&buffer{}))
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
			waitForState(t, pool, "discarded")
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
			if strings.Contains(logged.String(), "s3cret") {
				t.Errorf("the log shows the arguments: %s", logged)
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
	waitForState(t, pool, "completed")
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
	if attempt := waitForState(t, pool, "available"); attempt != 0 {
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
