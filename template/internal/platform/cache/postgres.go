package cache

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/settings"
)

// postgresStore keeps entries in the table cache_entries. The database's clock
// judges when they expire, so instances of the app need not agree on the time.
type postgresStore struct{ pool *pgxpool.Pool }

// hashed is what the table knows a key by: an index takes no long keys, and text
// no NUL byte.
func hashed(key string) []byte {
	sum := sha256.Sum256([]byte(key))
	return sum[:]
}

func (s *postgresStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	var value []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM cache_entries WHERE key = $1 AND expires_at > now()`, hashed(key)).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

func (s *postgresStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return errTTL
	}
	if value == nil {
		value = []byte{} // nil would be saved as NULL
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO cache_entries (key, value, expires_at)
		VALUES ($1, $2, now() + make_interval(secs => $3))
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, expires_at = excluded.expires_at`,
		hashed(key), value, ttl.Seconds())
	return err
}

func (s *postgresStore) Delete(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM cache_entries WHERE key = $1`, hashed(key))
	return err
}

type removeExpiredArgs struct{}

func (removeExpiredArgs) Kind() string { return "cache.remove_expired" }

type removeExpiredWorker struct {
	river.WorkerDefaults[removeExpiredArgs]
	pool *pgxpool.Pool
}

func (w *removeExpiredWorker) Work(ctx context.Context, _ *river.Job[removeExpiredArgs]) error {
	// In batches, each saved by itself, so that what is removed stays removed
	// when the job's time runs out. There is no index on expires_at: it would save
	// little here, and make every overwrite of an entry dearer.
	for {
		// The second condition spares an entry that was renewed in the meantime.
		removed, err := w.pool.Exec(ctx, `DELETE FROM cache_entries
			WHERE key IN (SELECT key FROM cache_entries WHERE expires_at <= now() LIMIT $1) AND expires_at <= now()`,
			settings.CacheCleanBatch)
		if err != nil || removed.RowsAffected() < settings.CacheCleanBatch {
			return err
		}
	}
}

// RegisterJobs adds the job that removes expired entries. Only Postgres needs it.
func RegisterJobs(r *jobs.Registry, c *Cache) {
	if s, ok := c.store.(*postgresStore); ok {
		jobs.Every(r, settings.CacheCleanInterval, &removeExpiredWorker{pool: s.pool})
	}
}
