// Package web holds the built web app, which npm run build writes to dist.
package web

import (
	"embed"
	"io/fs"
)

// In a fresh clone dist holds only .gitkeep, which "all:" includes: without any
// file this would not compile.
//
//go:embed all:dist
var dist embed.FS

// Files returns the built web app. It has no index.html before the first build.
func Files() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // only for an invalid name
	}
	return files
}
