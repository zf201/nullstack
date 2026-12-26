package cache

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/logging"
	"github.com/redis/go-redis/v9/maintnotifications"

	"example.com/app/internal/settings"
)

// redisStore keeps entries in a Redis, for all instances of the app. Redis removes
// expired ones itself.
type redisStore struct{ client *redis.Client }

// redisOptions reads the address. No error shows it, because it may hold a password.
func redisOptions(url string) (*redis.Options, error) {
	if !strings.HasPrefix(url, "redis://") && !strings.HasPrefix(url, "rediss://") {
		return nil, errURL
	}
	if splitsPassword(url) {
		return nil, errURL
	}
	options, err := redis.ParseURL(url)
	if err != nil {
		return nil, errURL // the parser's own error can quote the password
	}
	return options, nil
}

// splitsPassword reports whether a special character that is not percent-encoded
// ends the password too early. What is left of it would pass for a host or a
// port, which errors name.
func splitsPassword(url string) bool {
	_, rest, _ := strings.Cut(url, "://")
	// A "/", "?" or "#" ends the part with the password, so the "@" comes after it.
	if end := strings.IndexAny(rest, "/?#"); end >= 0 && strings.Contains(rest[end:], "@") {
		return true
	}
	// An address has no use for "#" or a second "@".
	return strings.Contains(rest, "#") || strings.Count(rest, "@") > 1
}

func newRedis(url string) (Store, io.Closer, error) {
	options, err := redisOptions(url)
	if err != nil {
		return nil, nil, err
	}
	// Without the first, the client goes on waiting when the context has ended.
	options.ContextTimeoutEnabled = true
	options.DialTimeout = settings.CacheTimeout
	options.ReadTimeout = settings.CacheTimeout
	options.WriteTimeout = settings.CacheTimeout
	options.DialerRetries = 1
	// The first limits the commands at once, the second the connections.
	options.PoolSize = settings.CacheRedisConns
	options.MaxActiveConns = settings.CacheRedisConns
	// One more try, on a new connection, after Redis has restarted. More would
	// only make callers wait while it is down.
	options.MaxRetries = 1
	// Only hosted Redis clusters send these.
	options.MaintNotificationsConfig = &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}
	// The client prints its own lines, past our logger and without end while
	// Redis is down. Its errors still reach us.
	logging.Disable()
	client := redis.NewClient(options)
	return &redisStore{client}, client, nil
}

func (s *redisStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	value, err := s.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

func (s *redisStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return errTTL // Redis would keep the value for ever
	}
	return s.client.Set(ctx, key, value, ttl).Err()
}

func (s *redisStore) Delete(ctx context.Context, key string) error {
	return s.client.Del(ctx, key).Err()
}
