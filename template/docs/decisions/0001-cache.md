# 0001: A cache with three drivers

**Decision.** `internal/platform/cache` keeps computed values in Postgres (the
default), in the app's memory, or in Redis; `CacheStore` in
`internal/settings/settings.go` chooses. The Redis client
is `github.com/redis/go-redis/v9`. Jobs stay on Postgres.

**Reasons.**
- A small app on shared hosting should need one service. Its database is there.
- Memory is fastest and needs nothing, for an app with one instance.
- Redis is for a busy app, or a host that offers it. go-redis is its usual,
  maintained Go client.
- A job is saved in the transaction of its data, so both exist or neither does.
  Another queue could lose one of the two, and would be one more service.

**Consequences.**
- Entries may vanish at any time, so only what can be computed again is cached.
  A cache that fails costs time, never a request.
- Postgres: the table is unlogged, so a crash empties it. An hourly job removes
  expired rows; without jobs (`serve --no-jobs`) they stay, unread. Nothing limits
  its size. `pg_dump --no-unlogged-table-data` leaves it out of backups.
- Memory: at most 10,000 entries and 64 MB. Each instance has its own, so during
  a deploy `Forget` reaches only one of two.
- Redis: a key is a prefix made of `BASE_URL` and the database, so apps can share
  a server, and a hash, because Redis quotes keys in some errors. Set the server
  to evict the least recently used entries when full (`allkeys-lru`).
