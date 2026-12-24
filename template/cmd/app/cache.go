package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// cachePrefix keeps this app's entries apart from those of other apps in a
// shared Redis. It is made of the address and the database, which differ between
// projects and are the same at every start.
func cachePrefix(baseURL string, pool *pgxpool.Pool) string {
	database := pool.Config().ConnConfig
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%s@%s:%d/%s", baseURL, database.User, database.Host, database.Port, database.Database))
	return hex.EncodeToString(sum[:8])
}
