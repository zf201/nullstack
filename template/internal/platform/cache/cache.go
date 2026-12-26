// Package cache keeps values that can be computed again, in memory, in Postgres
// or in Redis. It may lose any of them at any time, so sessions, sign-in codes,
// rate limits and whatever else must last belong in tables.
package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/settings"
)

// Store keeps bytes under keys until they expire. A key may be of any length and
// hold any bytes. All methods may be called at the same time.
type Store interface {
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error // ttl <= 0 is an error
	Delete(ctx context.Context, key string) error
}

var (
	errURL = errors.New("must be a redis:// or rediss:// address, such as redis://:password@host:6379/0, with special characters in the password percent-encoded")
	errTTL = errors.New("cache: the ttl must be more than zero")
)

// New returns the store with this name: postgres, which keeps its entries in p, memory,
// or redis, at redisURL. It does not connect, so a Redis that is down does not stop the
// app. The closer closes what New opened.
func New(store, redisURL string, p *pgxpool.Pool) (Store, io.Closer, error) {
	switch store {
	case "postgres":
		if p == nil {
			return nil, nil, errors.New("cache: the postgres store needs a database")
		}
		return &postgresStore{p}, nothingToClose{}, nil
	case "memory":
		return newMemory(), nothingToClose{}, nil
	case "redis":
		return newRedis(redisURL)
	}
	return nil, nil, errors.New("cache: the store must be postgres, memory or redis")
}

// CheckRedisURL reports whether New understands the address of a Redis. The error does
// not show it, because it may hold a password.
func CheckRedisURL(url string) error {
	_, err := redisOptions(url)
	return err
}

// nothingToClose is the closer of the stores that opened nothing themselves.
type nothingToClose struct{}

func (nothingToClose) Close() error { return nil }

// Cache is what the app uses a Store through: see Remember and Forget. A store
// that fails or is slow never fails the caller.
type Cache struct {
	store  Store
	prefix string
	log    *slog.Logger

	// Apart, so that failed reads do not hide that old data stays.
	failures, forgets throttle
}

// NewCache returns a cache in s. The prefix goes before every key, so that apps
// which share a store keep apart.
func NewCache(s Store, prefix string, l *slog.Logger) *Cache {
	return &Cache{store: s, prefix: prefix + ":", log: l}
}

// Remember returns the value stored under key. If there is none, it asks load,
// and stores what that returns for ttl. An error of load is returned, and nothing
// is stored. Calls at the same time for a missing key may each run load: there is
// no lock and no single flight.
//
// The value is stored as JSON, so only what JSON keeps comes back. A stored value
// that does not decode into T counts as missing, but one of an older shape may
// decode with fields left empty: put a version in the key, such as
// "offer:v2:"+id, and raise it when T changes. During a deploy the old and the
// new app share the entries.
func Remember[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, load func(context.Context) (T, error)) (T, error) {
	stored, found, err := c.get(ctx, key)
	down := err != nil && ctx.Err() == nil // not only because the caller left
	switch {
	case down:
		c.warn(&c.failures, "cache read failed", err)
	case found:
		var value T
		if json.Unmarshal(stored, &value) == nil {
			return value, nil
		}
	}

	value, err := load(ctx)
	if err != nil {
		var none T
		return none, err
	}
	// A store that has just failed is not waited for again.
	if !down {
		c.set(ctx, key, value, ttl)
	}
	return value, nil
}

// Forget removes what is stored under key. Call it after the data has changed. A
// Remember that loads at the same time may still store the old data, which then
// stays until its ttl ends.
func (c *Cache) Forget(ctx context.Context, key string) {
	// The data has changed, also when the caller is no longer waiting.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.CacheTimeout)
	defer cancel()
	if err := c.store.Delete(ctx, c.storeKey(key)); err != nil {
		c.warn(&c.forgets, "cache entry not removed, old data may be shown until it expires", err)
	}
}

// Check logs a warning if the store does not work, so that it shows at start.
func (c *Cache) Check(ctx context.Context) {
	if _, _, err := c.get(ctx, "check"); err != nil && ctx.Err() == nil {
		c.log.Warn("cache does not work, the app runs without it", "error", err)
	}
}

func (c *Cache) get(ctx context.Context, key string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, settings.CacheTimeout)
	defer cancel()
	return c.store.Get(ctx, c.storeKey(key))
}

func (c *Cache) set(ctx context.Context, key string, value any, ttl time.Duration) {
	encoded, err := json.Marshal(value)
	if err == nil {
		// The value is loaded, so it is kept, whether the caller still waits or not.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.CacheTimeout)
		defer cancel()
		err = c.store.Set(ctx, c.storeKey(key), encoded, ttl)
	}
	if err != nil {
		c.warn(&c.failures, "cache write failed", err)
	}
}

// storeKey is what the store knows key by. A hash, because a store may quote a
// key in an error, as Redis does, and a key may hold personal data.
func (c *Cache) storeKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return c.prefix + hex.EncodeToString(sum[:])
}

// warn logs a failure, without its key, which may hold personal data.
func (c *Cache) warn(t *throttle, message string, err error) {
	if unlogged, ok := t.allow(); ok {
		c.log.Warn(message, "error", err, "unlogged", unlogged)
	}
}

// throttle lets one message through in each CacheWarnInterval, so that an outage
// does not flood the log, and counts the others.
type throttle struct {
	mu      sync.Mutex
	last    time.Time
	skipped int
}

func (t *throttle) allow() (skipped int, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.last.IsZero() && time.Since(t.last) < settings.CacheWarnInterval {
		t.skipped++
		return 0, false
	}
	skipped, t.skipped, t.last = t.skipped, 0, time.Now()
	return skipped, true
}
