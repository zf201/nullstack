package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Failed counts the jobs whose last attempt failed within this time: those that were given
// up, and those that wait for another attempt, which can go on for weeks. A job that
// worked in the end does not count. Without the tables of the queue there are none.
func Failed(ctx context.Context, p *pgxpool.Pool, within time.Duration) (n int, err error) {
	var migrated bool
	if err := p.QueryRow(ctx, "SELECT to_regclass('river_job') IS NOT NULL").Scan(&migrated); err != nil || !migrated {
		return 0, err
	}
	err = p.QueryRow(ctx, `SELECT count(*) FROM river_job
		WHERE state IN ('discarded', 'retryable') AND attempted_at > now() - $1::interval`, within).Scan(&n)
	return n, err
}
