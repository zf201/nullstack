package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

// keyRetention is how long the key of InsertOnceTx is remembered. More than a year,
// so that a key for each year works too. It must not be shorter than the time in which
// a caller may ask with the same key again.
const keyRetention = 400 * 24 * time.Hour

// InsertOnceTx saves a job in tx, unless one of its kind was already saved with this
// key, such as "<user ID>:2026-12-24" for a daily mail. Then it does nothing, also if
// that job is done, failed for good or no longer in the queue. If two transactions use
// a key at the same time, the second waits for the end of the first, and saves its job
// only if the first is undone.
//
// The key is kept for keyRetention and is in the backups, so it holds IDs and days, no
// names or addresses. Whoever saves several jobs in one transaction should go through
// them in a fixed order, or two such transactions may wait for each other, and
// Postgres ends one of them with an error.
//
// It is about saving: like any other, the one job may still run twice.
func (c *Client) InsertOnceTx(ctx context.Context, tx pgx.Tx, key string, args river.JobArgs) error {
	// Not River's unique jobs: those know a job only as long as it is in the queue,
	// and finished ones leave it after settings.JobRetention.
	saved, err := tx.Exec(ctx, "INSERT INTO job_keys (kind, key) VALUES ($1, $2) ON CONFLICT DO NOTHING", args.Kind(), key)
	if err != nil {
		return fmt.Errorf("save the key of job %s: %w", args.Kind(), err)
	}
	if saved.RowsAffected() == 0 {
		return nil
	}
	return c.InsertTx(ctx, tx, args)
}

type removeKeysArgs struct{}

func (removeKeysArgs) Kind() string { return "jobs.remove_old_keys" }

type removeKeysWorker struct {
	river.WorkerDefaults[removeKeysArgs]
	pool *pgxpool.Pool
}

func (w *removeKeysWorker) Work(ctx context.Context, _ *river.Job[removeKeysArgs]) error {
	_, err := w.pool.Exec(ctx, "DELETE FROM job_keys WHERE created_at < now() - make_interval(secs => $1)", keyRetention.Seconds())
	return err
}

// RegisterJobs adds the job that removes the old keys of InsertOnceTx.
func RegisterJobs(c *Client) {
	Every(c, 24*time.Hour, &removeKeysWorker{pool: c.pool})
}
