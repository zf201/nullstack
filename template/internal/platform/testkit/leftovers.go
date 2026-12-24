package testkit

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DropLeftovers removes the databases that killed test runs left on the server at
// url, and returns their names. Those of tests that still run stay, and so does
// the finished template, which the next run copies.
func DropLeftovers(ctx context.Context, url string) (dropped []string, err error) {
	conn, err := connect(ctx, url)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.WithoutCancel(ctx)) // releases the locks
	rows, _ := conn.Query(ctx, `SELECT datname FROM pg_database WHERE starts_with(datname, $1)
		OR starts_with(datname, $2) AND right(datname, length($3)) = $3
		ORDER BY datname DESC`, // those of a restored user before the one with its name
		testPrefix, templatePrefix, unfinishedSuffix)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		key := useLock(testOf(name))
		if strings.HasPrefix(name, templatePrefix) {
			key = templateLock
		}
		var unused bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&unused); err != nil {
			return dropped, err
		}
		if !unused {
			continue
		}
		_, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize())
		const objectInUse = "55006"
		if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == objectInUse {
			continue
		}
		if err != nil {
			return dropped, fmt.Errorf("drop %s: %w", name, err)
		}
		dropped = append(dropped, name)
		if _, err := conn.Exec(ctx, dropUsers(name)); err != nil {
			return dropped, fmt.Errorf("drop the users of %s: %w", name, err)
		}
	}
	return dropped, nil
}

// useLock is the advisory lock that a test holds as long as it uses its database.
// Postgres releases it when the test's process dies.
func useLock(database string) int64 {
	hash := fnv.New64a()
	hash.Write([]byte(database))
	return int64(hash.Sum64()) //nolint:gosec // any 64 bits make a lock number
}
