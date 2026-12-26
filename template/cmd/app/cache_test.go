package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/app/internal/platform/cache"
	"example.com/app/internal/platform/config"
)

// testCache is a memory cache, for tests of newApp.
func testCache(t *testing.T) *cache.Cache {
	t.Helper()
	store, _, err := cache.New("memory", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return cache.NewCache(store, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// useCache makes the app keep its cache there, whatever settings.go says.
func useCache(t *testing.T, store, redisURL string) {
	t.Helper()
	changeConfig(t, func(cfg *config.Config) { cfg.CacheStore, cfg.RedisURL = store, redisURL })
}

func TestCachePrefix(t *testing.T) {
	prefix := func(baseURL, databaseURL string) string {
		t.Helper()
		pool, err := pgxpool.New(t.Context(), databaseURL) // does not connect
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		return cachePrefix(baseURL, pool)
	}
	const site, database = "https://a.example.com", "postgres://app:one@127.0.0.1:5432/app"
	first := prefix(site, database)
	if len(first) != 16 || prefix(site, database) != first {
		t.Errorf("prefix = %q, want the same 16 characters at each start", first)
	}
	if prefix(site, "postgres://app:two@127.0.0.1:5432/app") != first {
		t.Error("a new database password changes the prefix")
	}
	for name, other := range map[string]string{
		"address":  prefix("https://b.example.com", database),
		"database": prefix(site, "postgres://app:one@127.0.0.1:5432/other"),
		"server":   prefix(site, "postgres://app:one@127.0.0.1:5433/app"),
		"user":     prefix(site, "postgres://other:one@127.0.0.1:5432/app"),
	} {
		if other == first {
			t.Errorf("another %s has the same prefix", name)
		}
	}
}

// Only the postgres cache has something to clean, and only if jobs run.
func TestRunServeCleansThePostgresCache(t *testing.T) {
	for name, c := range map[string]struct {
		store  string
		args   []string
		cleans bool
	}{
		"postgres":     {store: "postgres", cleans: true},
		"memory":       {store: "memory"},
		"without jobs": {store: "postgres", args: []string{"--no-jobs"}},
	} {
		t.Run(name, func(t *testing.T) {
			url := migratedDatabase(t)
			setEnv(t, "DATABASE_URL", url)
			useCache(t, c.store, "")
			conn, err := pgx.Connect(t.Context(), url)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(context.Background())
			count := func(state string) (n int) {
				err := conn.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'cache.remove_expired' AND state::text LIKE $1", state).Scan(&n)
				if err != nil {
					t.Fatal(err)
				}
				return n
			}

			app := startServe(t, c.args...)
			if c.cleans {
				waitFor(t, "the cleanup", func() bool { return count("completed") == 1 })
			}
			app.stop()
			if n := count("%"); !c.cleans && n != 0 {
				t.Errorf("%d cleanup jobs, want none", n)
			}
			// Not WARN: the check at start may miss its time limit on a slow machine.
			if strings.Contains(app.stdout.String(), "ERROR") {
				t.Errorf("log = %s, want no error", app.stdout)
			}
		})
	}
}

// The cache is optional: without its Redis the app runs, and says so.
func TestRunServeWithoutRedis(t *testing.T) {
	setEnv(t, "DATABASE_URL", migratedDatabase(t))
	useCache(t, "redis", "redis://:s3cret@127.0.0.1:1")
	app := startServe(t)
	waitFor(t, "the warning", func() bool { return strings.Contains(app.stdout.String(), "cache does not work") })
	app.stop()
	if strings.Contains(app.stdout.String(), "s3cret") {
		t.Errorf("the log shows the password: %s", app.stdout)
	}
}
