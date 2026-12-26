# Cache

This page shows how to keep the result of slow work for a while, and where it is kept.

Use the cache only for what the app can compute again. An entry can vanish at any time. What must last, such as sessions or limits on sign-in attempts, belongs in a table.

## Keep a value

`cache.Remember` returns the stored value. If there is none, it calls your function and stores the result:

```go
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Customer, error) {
	return cache.Remember(ctx, s.cache, "customer:v1:"+id.String(), 10*time.Minute,
		func(ctx context.Context) (Customer, error) { return s.load(ctx, id) })
}
```

When the data changes, remove the entry:

```go
s.cache.Forget(ctx, "customer:v1:"+id.String())
```

- The value is stored as JSON.
- Raise the `v1` in the key when the type changes. Otherwise the new code may read old entries.
- If your function returns an error, nothing is stored.
- A cache that is down never breaks a request. The app does the slow work, and logs a warning.

No module uses the cache yet. To use it in yours, add a `*cache.Cache` to its `NewService`, and pass `p.cache` in `addModules` in `cmd/app/app.go`.

## Choose where values are kept

Set `CacheStore` in `internal/settings/settings.go`:

| `CacheStore` | Good for |
|---|---|
| `"postgres"`, as it comes | most apps: there is no other service to run |
| `"memory"` | one copy of the app, and the most speed; a restart empties it |
| `"redis"` | a busy app, or a server that already has Redis; its address is in [`REDIS_URL`](settings.md#redis_url) |

With `"memory"`, each copy of the app has its own entries, so `Forget` reaches only one of them.

## Try Redis on your computer

`compose.yaml` has a Redis that does not start by itself:

```sh
docker compose --profile redis up -d redis
```

Its address is already in `.env`, as `REDIS_URL`. So set `CacheStore = "redis"`, and `null dev` uses it.

The reasons for these three are in the [decision record](../template/docs/decisions/0001-cache.md).
