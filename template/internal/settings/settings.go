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
	// DatabaseConns is the most connections the app holds, besides one on which it
	// hears of new jobs; shared hosting allows few.
	DatabaseConns = 5
	// DatabaseConnectTimeout is how long the app waits for the database to answer.
	DatabaseConnectTimeout = 10 * time.Second
)

// Jobs
const (
	// JobWorkers is how many jobs run at the same time. Each may hold a database
	// connection, and requests need some too.
	JobWorkers = 2
	// JobTimeout is how long one attempt at a job may take.
	JobTimeout = time.Minute
	// JobShutdownTimeout is how long running jobs may take to finish when the app
	// stops, after the requests. A job that is cut off runs again.
	JobShutdownTimeout = 5 * time.Second
)

// Mail
const (
	// MailTimeout is how long sending one message may take.
	MailTimeout = 30 * time.Second
)

// Lists
const (
	// PageSize is how many entries a list returns at a time.
	PageSize = 50
)
