// Package settings holds the values a project may want to change and that are the
// same on every server. Values that differ per server, and secrets, come from the
// environment: see platform/config.
package settings

import "time"

// Web server
const (
	// MaxBodyBytes limits a request body, unless the operation sets its own limit.
	MaxBodyBytes = 1 << 20 // 1 MB
	// ShutdownTimeout is how long open requests may take to finish when the app stops.
	ShutdownTimeout = 8 * time.Second
)

// Database
const (
	// DatabaseConns is the most connections the app holds; shared hosting allows few.
	DatabaseConns = 5
	// DatabaseConnectTimeout is how long the app waits for the database to answer.
	DatabaseConnectTimeout = 10 * time.Second
)

// Lists
const (
	// PageSize is how many entries a list returns at a time.
	PageSize = 50
)
