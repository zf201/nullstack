// Package jobs runs work outside of requests. A job is saved in the transaction
// of the data it belongs to, so it exists only if that data does.
//
// Every job must be safe to run twice: it runs again after a failure, and also
// when the app stops before the result is saved.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"example.com/app/internal/platform/log"
	"example.com/app/internal/settings"
)

// Client saves jobs and, between Start and Stop, works them.
type Client struct {
	river   *river.Client[pgx.Tx]
	pool    *pgxpool.Pool
	log     *slog.Logger
	workers *river.Workers
	run     map[string]func(ctx context.Context, args []byte) error // by kind
	regular map[string]*river.PeriodicJob                           // by kind
}

// New returns a client that keeps its jobs in p. Workers are added to it until
// Start is called.
func New(p *pgxpool.Pool, l *slog.Logger) (*Client, error) {
	c := &Client{
		pool: p, log: l, workers: river.NewWorkers(),
		run:     map[string]func(context.Context, []byte) error{},
		regular: map[string]*river.PeriodicJob{},
	}
	client, err := river.NewClient(riverpgxv5.New(p), &river.Config{
		CancelledJobRetentionPeriod: settings.JobRetention,
		CompletedJobRetentionPeriod: settings.JobRetention,
		DiscardedJobRetentionPeriod: settings.JobRetention,
		ErrorHandler:                failures{l},
		JobTimeout:                  settings.JobTimeout,
		Logger:                      slog.New(quiet{l.Handler()}),
		Middleware:                  []rivertype.Middleware{river.WorkerMiddlewareFunc(maskErrors)},
		Queues:                      map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: settings.JobWorkers}},
		RescueStuckJobsAfter:        settings.JobRescueAfter,
		Workers:                     c.workers,
	})
	if err != nil {
		return nil, err
	}
	c.river = client
	return c, nil
}

// Add registers the worker for one kind of job. It panics if the kind already
// has one, which stops the app from starting. With a nil client it does nothing, as
// for the OpenAPI document, which needs no jobs.
func Add[A river.JobArgs](c *Client, w river.Worker[A]) {
	if c == nil {
		return
	}
	river.AddWorker(c.workers, w)
	var kind A
	c.run[kind.Kind()] = func(ctx context.Context, encoded []byte) error {
		var args A
		if err := json.Unmarshal(encoded, &args); err != nil {
			return err
		}
		row := &rivertype.JobRow{Kind: args.Kind(), EncodedArgs: encoded, Attempt: 1, MaxAttempts: 1, CreatedAt: time.Now()}
		return w.Work(ctx, &river.Job[A]{JobRow: row, Args: args})
	}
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
	if len(c.run) == 0 {
		return nil
	}
	if _, err := c.river.PeriodicJobs().AddManySafely(slices.Collect(maps.Values(c.regular))); err != nil {
		return fmt.Errorf("start regular jobs: %w", err)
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

// Kinds are the names of the jobs that this app has.
func (c *Client) Kinds() []string { return slices.Sorted(maps.Keys(c.run)) }

// Run works a job of this kind at once, in this process, without saving it. It is
// for development and tests. It takes the arguments of the newest saved job of the
// kind; a regular job needs none.
func (c *Client) Run(ctx context.Context, kind string) error {
	run, ok := c.run[kind]
	if !ok {
		return fmt.Errorf("there is no job %q, only: %s", kind, strings.Join(c.Kinds(), ", "))
	}
	args := []byte("{}")
	if _, regular := c.regular[kind]; !regular {
		err := c.pool.QueryRow(ctx, "SELECT args FROM river_job WHERE kind = $1 ORDER BY id DESC LIMIT 1", kind).Scan(&args)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("no job %s was saved yet, so there are no arguments to run it with", kind)
		}
		if err != nil {
			return err
		}
	}
	return run(ctx, args)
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
