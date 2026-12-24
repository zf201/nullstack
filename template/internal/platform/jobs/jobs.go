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

	"example.com/app/internal/platform/log"
	"example.com/app/internal/settings"
)

// Registry holds the workers of all modules.
type Registry struct {
	workers  *river.Workers
	empty    bool
	periodic []*river.PeriodicJob
}

// NewRegistry returns a registry without workers.
func NewRegistry() *Registry {
	return &Registry{workers: river.NewWorkers(), empty: true}
}

// Add registers the worker for one kind of job. It panics if the kind already
// has one, which stops the app from starting.
func Add[A river.JobArgs](r *Registry, w river.Worker[A]) {
	river.AddWorker(r.workers, w)
	r.empty = false
}

// Every registers the worker of a job that nobody saves: it is saved when the
// jobs start, and then at each interval, by one of the instances if several run.
// A failed attempt is not repeated, because the next run does the work. Like Add,
// it panics if the kind already has a worker. It has to be called before Start.
func Every[A river.JobArgs](r *Registry, interval time.Duration, w river.Worker[A]) {
	Add(r, w)
	var args A
	r.periodic = append(r.periodic, river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) { return args, &river.InsertOpts{MaxAttempts: 1} },
		&river.PeriodicJobOpts{ID: args.Kind(), RunOnStart: true},
	))
}

// Client saves jobs and, between Start and Stop, works them.
type Client struct {
	river    *river.Client[pgx.Tx]
	registry *Registry
	log      *slog.Logger
}

// New returns a client that keeps its jobs in p. Workers can be added to r until
// Start is called, because River looks them up only when it saves or works a job.
func New(p *pgxpool.Pool, r *Registry, l *slog.Logger) (*Client, error) {
	client, err := river.NewClient(riverpgxv5.New(p), &river.Config{
		ErrorHandler:         failures{l},
		JobTimeout:           settings.JobTimeout,
		Logger:               slog.New(quiet{l.Handler()}),
		Middleware:           []rivertype.Middleware{river.WorkerMiddlewareFunc(maskErrors)},
		Queues:               map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: settings.JobWorkers}},
		RescueStuckJobsAfter: settings.JobRescueAfter,
		Workers:              r.workers,
	})
	if err != nil {
		return nil, err
	}
	return &Client{river: client, registry: r, log: l}, nil
}

// InsertTx saves a job in tx. It fails if no worker for the job is registered.
func (c *Client) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs) error {
	if _, err := c.river.InsertTx(ctx, tx, args, nil); err != nil {
		return fmt.Errorf("save job %s: %w", args.Kind(), err)
	}
	return nil
}

// Start begins to work jobs. They go on when ctx ends, until Stop is called.
// Without any worker there is nothing to start.
func (c *Client) Start(ctx context.Context) error {
	if c.registry.empty {
		return nil
	}
	if _, err := c.river.PeriodicJobs().AddManySafely(c.registry.periodic); err != nil {
		return fmt.Errorf("start periodic jobs: %w", err)
	}
	if err := c.river.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	return nil
}

// Stop takes no more jobs and lets the running ones finish until ctx ends. Then
// it interrupts them, to be run again later. It returns an error if some still
// do not return. Without Start it does nothing.
func (c *Client) Stop(ctx context.Context) error {
	if c.river.Stop(ctx) == nil {
		return nil
	}
	c.log.Warn("jobs interrupted at shutdown")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.JobInterruptTimeout)
	defer cancel()
	if err := c.river.StopAndCancel(ctx); err != nil {
		return fmt.Errorf("jobs still running: %w", err)
	}
	return nil
}

// maskErrors hides email addresses in what a job fails with. River saves that
// text with the job, and so it also ends up in backups.
func maskErrors(ctx context.Context, _ *rivertype.JobRow, work func(context.Context) error) error {
	defer func() {
		if value := recover(); value != nil {
			panic(log.MaskEmails(fmt.Sprint(value))) // River saves this one too
		}
	}()
	if err := work(ctx); err != nil {
		return maskedError{err}
	}
	return nil
}

// maskedError leaves the original within reach of errors.Is and errors.As, by
// which River knows an interrupted job from a failed one.
type maskedError struct{ err error }

func (e maskedError) Error() string { return log.MaskEmails(e.err.Error()) }

func (e maskedError) Unwrap() error { return e.err }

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
