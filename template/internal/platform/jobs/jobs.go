// Package jobs runs work outside of requests. A job is saved in the transaction
// of the data it belongs to, so it exists only if that data does.
//
// Every job must be safe to run twice: it runs again after a failure, and also
// when the app stops before the result is saved.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"example.com/app/internal/settings"
)

// interruptTimeout is how long interrupted jobs may take to return.
const interruptTimeout = 2 * time.Second

// Registry holds the workers of all modules.
type Registry struct{ workers *river.Workers }

// NewRegistry returns a registry without workers.
func NewRegistry() *Registry {
	return &Registry{workers: river.NewWorkers()}
}

// Add registers the worker for one kind of job. It panics if the kind already
// has one, which stops the app from starting.
func Add[A river.JobArgs](r *Registry, w river.Worker[A]) {
	river.AddWorker(r.workers, w)
}

// Client saves jobs and, between Start and Stop, works them.
type Client struct {
	pool     *pgxpool.Pool
	registry *Registry
	log      *slog.Logger
	inserter *river.Client[pgx.Tx]
	worker   *river.Client[pgx.Tx] // nil until Start
}

// New returns a client that saves jobs in p. Workers can be added to r until
// Start is called.
func New(p *pgxpool.Pool, r *Registry, l *slog.Logger) (*Client, error) {
	// River wants to know every worker when it creates a client that works jobs.
	// One that only inserts looks a worker up when it saves a job.
	inserter, err := river.NewClient(riverpgxv5.New(p), &river.Config{
		Logger:  slog.New(quiet{l.Handler()}),
		Workers: r.workers,
	})
	if err != nil {
		return nil, err
	}
	return &Client{pool: p, registry: r, log: l, inserter: inserter}, nil
}

// InsertTx saves a job in tx. It fails if no worker for the job is registered.
func (c *Client) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs) error {
	if _, err := c.inserter.InsertTx(ctx, tx, args, nil); err != nil {
		return fmt.Errorf("save job %s: %w", args.Kind(), err)
	}
	return nil
}

// Start begins to work jobs. They go on when ctx ends, until Stop is called.
func (c *Client) Start(ctx context.Context) error {
	worker, err := river.NewClient(riverpgxv5.New(c.pool), &river.Config{
		ErrorHandler: failures{c.log},
		JobTimeout:   settings.JobTimeout,
		Logger:       slog.New(quiet{c.log.Handler()}),
		Queues:       map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: settings.JobWorkers}},
		Workers:      c.registry.workers,
	})
	if err != nil {
		return err
	}
	if err := worker.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	c.worker = worker
	return nil
}

// Stop takes no more jobs and lets the running ones finish until ctx ends. Then
// it interrupts them, to be run again later. It returns an error if some still
// do not return. Without Start it does nothing.
func (c *Client) Stop(ctx context.Context) error {
	if c.worker == nil || c.worker.Stop(ctx) == nil {
		return nil
	}
	c.log.Warn("jobs interrupted at shutdown")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), interruptTimeout)
	defer cancel()
	if err := c.worker.StopAndCancel(ctx); err != nil {
		return fmt.Errorf("jobs still running: %w", err)
	}
	return nil
}

// failures logs failed attempts, without the arguments of the job.
type failures struct{ log *slog.Logger }

func (f failures) HandleError(_ context.Context, job *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	f.log.Error("job failed", "kind", job.Kind, "jobId", job.ID, "attempt", job.Attempt, "error", err)
	return nil
}

func (f failures) HandlePanic(_ context.Context, job *rivertype.JobRow, value any, trace string) *river.ErrorHandlerResult {
	f.log.Error("job failed", "kind", job.Kind, "jobId", job.ID, "attempt", job.Attempt, "error", fmt.Sprint(value), "trace", trace)
	return nil
}

// quiet drops River's routine lines, such as regular counts of finished jobs.
type quiet struct{ slog.Handler }

func (q quiet) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn && q.Handler.Enabled(ctx, level)
}

func (q quiet) WithAttrs(attrs []slog.Attr) slog.Handler { return quiet{q.Handler.WithAttrs(attrs)} }

func (q quiet) WithGroup(name string) slog.Handler { return quiet{q.Handler.WithGroup(name)} }
