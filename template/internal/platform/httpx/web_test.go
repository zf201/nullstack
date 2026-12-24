package httpx_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"example.com/app/internal/platform/httpx"
)

const page = "<!doctype html><title>App</title>"

var builtApp = fstest.MapFS{
	".gitkeep":            {},
	"index.html":          {Data: []byte(page)},
	"icon.svg":            {Data: []byte("<svg/>")},
	"assets/app-x1.js":    {Data: []byte("run()")},
	"assets/app-x1.css":   {Data: []byte("p{}")},
	"assets/fonts/a.woff": {Data: []byte("font")},
}

func TestWeb(t *testing.T) {
	const year = "public, max-age=31536000, immutable"
	h := httpx.Web(builtApp)
	for _, c := range []struct {
		method, path string
		status       int
		contentType  string // the start of it
		cache        string
		body         string // "" is not checked
	}{
		{"GET", "/", 200, "text/html", "no-store", page},
		{"GET", "/customers", 200, "text/html", "no-store", page},
		{"GET", "/customers?search=a.b", 200, "text/html", "no-store", page},
		{"GET", "/customers/", 200, "text/html", "no-store", page},
		{"GET", "/v1.2/customers", 200, "text/html", "no-store", page},
		{"GET", "/index.html", 200, "text/html", "no-store", page},
		{"GET", "/assetsx", 200, "text/html", "no-store", page},
		{"GET", "/icon.svg", 200, "image/svg+xml", "no-store", "<svg/>"},
		{"GET", "/assets/app-x1.js", 200, "text/javascript", year, "run()"},
		{"GET", "/assets/app-x1.css", 200, "text/css", year, "p{}"},
		{"GET", "/assets/fonts/a.woff", 200, "", year, "font"},
		{"GET", "/assets/missing.js", 404, "text/plain", "no-store", ""},
		{"GET", "/assets/missing", 404, "text/plain", "no-store", ""},
		{"GET", "/assets/", 404, "text/plain", "no-store", ""},
		{"GET", "/assets", 404, "text/plain", "no-store", ""},
		{"GET", "/assets/fonts", 404, "text/plain", "no-store", ""},
		{"GET", "/missing.png", 404, "text/plain", "no-store", ""},
		{"GET", "/customers/missing.js", 404, "text/plain", "no-store", ""},
		{"GET", "/.gitkeep", 404, "text/plain", "no-store", ""},
		{"GET", "/.env", 404, "text/plain", "no-store", ""},
		{"GET", "/%2e%2e/secret.txt", 404, "text/plain", "no-store", ""},
		{"POST", "/customers", 405, "text/plain", "no-store", ""},
		{"DELETE", "/assets/app-x1.js", 405, "text/plain", "no-store", ""},
		{"OPTIONS", "/", 405, "text/plain", "no-store", ""},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		header := rec.Result().Header
		if rec.Code != c.status || !strings.HasPrefix(header.Get("Content-Type"), c.contentType) || header.Get("Cache-Control") != c.cache {
			t.Errorf("%s %s = %d, %q, %q; want %d, %q, %q", c.method, c.path,
				rec.Code, header.Get("Content-Type"), header.Get("Cache-Control"), c.status, c.contentType, c.cache)
		}
		if c.body != "" && rec.Body.String() != c.body {
			t.Errorf("%s %s body = %q, want %q", c.method, c.path, rec.Body, c.body)
		}
		if c.status == 405 && header.Get("Allow") != "GET, HEAD" {
			t.Errorf("%s %s: Allow = %q", c.method, c.path, header.Get("Allow"))
		}
	}
}

func TestWebAnswersHeadWithoutABody(t *testing.T) {
	server := httptest.NewServer(httpx.Web(builtApp))
	defer server.Close()
	for path, length := range map[string]int64{"/customers": int64(len(page)), "/assets/app-x1.js": 5} {
		res, err := http.Head(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || res.ContentLength != length || len(body) > 0 || err != nil {
			t.Errorf("HEAD %s = %d, length %d, body %q, %v", path, res.StatusCode, res.ContentLength, body, err)
		}
	}
}

func TestWebSaysThatTheAppIsNotBuilt(t *testing.T) {
	h := httpx.Web(fstest.MapFS{".gitkeep": {}})
	for path, status := range map[string]int{"/": 503, "/customers": 503, "/index.html": 503, "/icon.svg": 404, "/assets/app.js": 404} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != status || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s = %d, %v; want %d as uncached text", path, rec.Code, rec.Header(), status)
		}
		if status == 503 && !strings.Contains(rec.Body.String(), "npm run build") {
			t.Errorf("%s body = %q, want how to build", path, rec.Body)
		}
	}
}
