package httpx

import (
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// notBuilt is for whoever runs the app from a fresh clone. Under null dev the pages come
// from Vite, on another port.
const notBuilt = `The web app is not built. In the folder web/ run:

  npm ci
  npm run build

Then build and start the app again.`

// Web serves the built web app. Paths that are not files answer with index.html,
// where the app finds the page itself. But a path that looks like a file, such as
// a missing icon, is a 404, because HTML in its place would only confuse.
func Web(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeText(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/")
		inAssets := name == "assets" || strings.HasPrefix(name, "assets/")
		hidden := strings.Contains(r.URL.Path, "/.") // such as .gitkeep
		switch {
		case !hidden && isFile(files, name):
			if inAssets {
				// The build puts a hash of the content in these names.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			serveFile(w, r, files, name)
		case name == "index.html" || !hidden && !inAssets && !strings.Contains(path.Base(r.URL.Path), "."):
			if !isFile(files, "index.html") {
				writeText(w, http.StatusServiceUnavailable, notBuilt)
				return
			}
			serveFile(w, r, files, "index.html")
		default:
			writeText(w, http.StatusNotFound, "Not found")
		}
	})
}

func isFile(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}

// serveFile exists because http.ServeFileFS redirects requests for index.html.
func serveFile(w http.ResponseWriter, r *http.Request, files fs.FS, name string) {
	f, err := files.Open(name)
	if err != nil {
		panic(err) // the files are part of the binary
	}
	defer f.Close()
	// Embedded files have no time, and can seek.
	http.ServeContent(w, r, name, time.Time{}, f.(io.ReadSeeker))
}

func writeText(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	// A failed write means the client has gone; there is nobody to tell.
	_, _ = io.WriteString(w, text+"\n")
}
