// Package db holds the database files that are built into the binary.
package db

import (
	"embed"
	"io/fs"
)

//go:embed migrations/*.sql
var files embed.FS

// Migrations holds every migration file, at its root.
var Migrations, _ = fs.Sub(files, "migrations") // fails only on an invalid path
