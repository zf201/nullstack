package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)

// fakeRegistry knows the packages "direct" and "@scope/deep", with versions
// published the given numbers of days ago.
func fakeRegistry(t *testing.T, days map[string]map[string]float64) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "nullstack" {
			t.Errorf("User-Agent = %q, want nullstack", got)
		}
		versions, ok := days[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		var times, list []string
		newest := now.AddDate(-1, 0, 0)
		for version, age := range versions {
			published := now.Add(-time.Duration(age * 24 * float64(time.Hour)))
			if published.After(newest) {
				newest = published
			}
			times = append(times, fmt.Sprintf("%q: %q", version, published.Format(time.RFC3339Nano)))
			list = append(list, fmt.Sprintf("%q: {}", version))
		}
		w.Header().Set("Last-Modified", newest.Format(http.TimeFormat))
		if r.Method == http.MethodGet {
			fmt.Fprintf(w, `{"versions": {%s}, "time": {"modified": "x", %s}}`, strings.Join(list, ","), strings.Join(times, ","))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

const (
	directEntry = `"node_modules/direct": {"version": "1.0.0", "resolved": "https://registry.npmjs.org/direct/-/direct-1.0.0.tgz"}`
	deepEntry   = `"node_modules/direct/node_modules/@scope/deep": {"version": "2.1.0", "resolved": "https://registry.npmjs.org/@scope/deep/-/deep-2.1.0.tgz"}`
)

func lockfile(entries ...string) []byte {
	return []byte(`{"packages": {"": {"name": "web"}, ` + strings.Join(entries, ", ") + `}}`)
}

func TestPackageAge(t *testing.T) {
	check := func(url string, ci bool, lock, base []byte) (failed int, output string) {
		t.Helper()
		p := packageAge{registry: url, now: now, ci: ci, timeout: 5 * time.Second}
		var out strings.Builder
		failed, _ = RunSteps(t.Context(), &out, []Step{{Name: "package age", Run: func(ctx context.Context, w io.Writer) error {
			return p.check(ctx, w, lock, base)
		}}})
		return failed, out.String()
	}
	all := lockfile(directEntry, deepEntry)

	young := fakeRegistry(t, map[string]map[string]float64{
		"direct":      {"1.0.0": 8},
		"@scope/deep": {"1.9.0": 90, "2.0.9": 30, "2.0.10": 20, "2.1.0-rc.1": 9, "2.1.0": 6},
	})
	failed, out := check(young.URL, false, all, nil)
	if failed != 1 || !strings.Contains(out, "@scope/deep 2.1.0 is 6 days old") || !strings.Contains(out, "2.0.10") || !strings.Contains(out, "npm install") {
		t.Errorf("failed = %d, %s; want the young package, its age and the version to use", failed, out)
	}
	if strings.Contains(out, "direct 1.0.0") || strings.Contains(out, "rc.1") {
		t.Errorf("output names a package that is old enough, or a pre-release: %s", out)
	}
	if failed, out := check(young.URL, false, all, all); failed != 0 {
		t.Errorf("failed = %d, %s; want packages as on the main branch left alone", failed, out)
	}
	if failed, _ := check(young.URL, false, all, lockfile(directEntry)); failed != 1 {
		t.Error("a package that the main branch does not have was not checked")
	}

	old := fakeRegistry(t, map[string]map[string]float64{"direct": {"1.0.0": 8}, "@scope/deep": {"2.1.0": 7.01, "2.2.0": 1}})
	if failed, out := check(old.URL, true, all, nil); failed != 0 {
		t.Errorf("failed = %d, %s; want 0 for packages of 7 days and more", failed, out)
	}

	gone := httptest.NewServer(nil)
	gone.Close()
	if failed, out := check(gone.URL, false, all, nil); failed != 0 || !strings.Contains(out, "npm registry") {
		t.Errorf("failed = %d, %s; want only a warning without a network", failed, out)
	}
	if failed, out := check(gone.URL, true, all, nil); failed != 1 || !strings.Contains(out, "npm registry") || strings.Contains(out, "npm install") {
		t.Errorf("failed = %d, %s; want a failure in CI, and no advice about versions", failed, out)
	}
}

func TestPackageAgeOfUnusualPackages(t *testing.T) {
	registry := fakeRegistry(t, map[string]map[string]float64{"real": {"1.0.0": 2}, "direct": {"3.0.0": 1}})
	for name, c := range map[string]struct{ entry, want string }{
		"alias":           {`"node_modules/nice": {"name": "real", "version": "1.0.0", "resolved": "https://registry.npmjs.org/real/-/real-1.0.0.tgz"}`, "real 1.0.0 is 2 days old"},
		"alias not named": {`"node_modules/nice": {"version": "1.0.0", "resolved": "https://registry.npmjs.org/real/-/real-1.0.0.tgz"}`, "real 1.0.0 is 2 days old"},
		"from elsewhere":  {`"node_modules/x": {"version": "1.0.0", "resolved": "git+ssh://git@example.com/x.git#abc"}`, "x 1.0.0 does not come from the npm registry"},
		"unknown package": {`"node_modules/nowhere": {"version": "1.0.0", "resolved": "https://registry.npmjs.org/nowhere/-/nowhere-1.0.0.tgz"}`, "nowhere 1.0.0 is not in the npm registry"},
		"unknown version": {directEntry, "direct 1.0.0 is not in the npm registry"},
		"bundled":         {`"node_modules/y/node_modules/z": {"version": "1.0.0", "inBundle": true}`, ""},
		"local folder":    {`"node_modules/w": {"resolved": "packages/w", "link": true}, "packages/w": {"version": "1.0.0"}`, ""},
		"local, long":     {`"node_modules/secret": {"resolved": "packages/widgets", "link": true}, "packages/widgets": {"name": "secret", "version": "1.0.0"}`, ""},
		"below a folder":  {`"packages/w/node_modules/real": {"version": "1.0.0", "resolved": "https://registry.npmjs.org/real/-/real-1.0.0.tgz"}`, "real 1.0.0 is 2 days old"},
		"tarball":         {`"node_modules/real": {"version": "1.0.0", "resolved": "https://example.com/real-1.0.0.tgz"}`, "real 1.0.0 does not come from the npm registry"},
		"local tarball":   {`"node_modules/real": {"version": "1.0.0", "resolved": "file:real-1.0.0.tgz"}`, "real 1.0.0 does not come from the npm registry"},
		"other registry":  {`"node_modules/real": {"version": "1.0.0", "resolved": "https://npm.example.com/real/-/real-1.0.0.tgz"}`, "real 1.0.0 does not come from the npm registry"},
		"no address":      {`"node_modules/real": {"version": "1.0.0"}`, "real 1.0.0 does not come from the npm registry"},
		"odd address":     {`"node_modules/real": {"version": "1.0.0", "resolved": "https://registry.npmjs.org/real-1.0.0.tgz"}`, "real 1.0.0 does not come from the npm registry"},
	} {
		var out strings.Builder
		p := packageAge{registry: registry.URL, now: now, timeout: 5 * time.Second}
		err := p.check(t.Context(), &out, lockfile(c.entry), nil)
		if (err != nil) != (c.want != "") || !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: %v, %q; want %q", name, err, out.String(), c.want)
		}
	}
}

// What is not from the npm registry may have a private name.
func TestPackageAgeAsksOnlyAboutPublicPackages(t *testing.T) {
	asked := make(chan string, 20)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Path
		http.NotFound(w, r)
	}))
	p := packageAge{registry: registry.URL, now: now, timeout: 5 * time.Second}
	p.check(t.Context(), io.Discard, lockfile(
		`"packages/widgets": {"name": "secret", "version": "1.0.0"}`,
		`"node_modules/secret": {"resolved": "packages/widgets", "link": true}`,
		`"node_modules/private": {"version": "1.0.0", "resolved": "https://npm.example.com/private/-/private-1.0.0.tgz"}`,
		`"node_modules/unsaid": {"version": "1.0.0"}`,
	), nil)
	registry.Close()
	close(asked)
	for path := range asked {
		t.Errorf("asked the registry about %s", path)
	}
}

func TestPackageAgeNeedsAList(t *testing.T) {
	registry := fakeRegistry(t, nil)
	for _, lock := range []string{`{}`, `{"lockfileVersion": 1, "dependencies": {"x": {"version": "1.0.0"}}}`, `{"packages": {}}`, ``} {
		p := packageAge{registry: registry.URL, now: now, timeout: 5 * time.Second}
		if err := p.check(t.Context(), io.Discard, []byte(lock), nil); err == nil || !strings.Contains(err.Error(), "package-lock.json") {
			t.Errorf("check(%s) = %v, want a failure that names the file", lock, err)
		}
	}
}

// A source that changed under the same version is another package.
func TestPackageAgeSeesAnotherSource(t *testing.T) {
	entry := func(host string) []byte {
		return lockfile(`"node_modules/x": {"version": "1.0.0", "resolved": "https://` + host + `/x.tgz"}`)
	}
	p := packageAge{registry: "http://127.0.0.1:1", now: now, timeout: 5 * time.Second}
	if err := p.check(t.Context(), io.Discard, entry("a.example.com"), entry("a.example.com")); err != nil {
		t.Errorf("check = %v, want a package as on the main branch left alone", err)
	}
	if err := p.check(t.Context(), io.Discard, entry("b.example.com"), entry("a.example.com")); err == nil {
		t.Error("a package from another place passed")
	}
}

// The requests run beside the step, where its own recovery does not reach.
func TestPackageAgeSurvivesAPanic(t *testing.T) {
	p := packageAge{registry: "http://127.0.0.1:1", now: now, timeout: 5 * time.Second, transport: panicking{}}
	failed, _ := RunSteps(t.Context(), io.Discard, []Step{{Name: "package age", Run: func(ctx context.Context, w io.Writer) error {
		return p.check(ctx, w, lockfile(directEntry), nil)
	}}})
	if failed != 1 {
		t.Errorf("failed = %d, want 1: a panic is no missing network", failed)
	}
}

type panicking struct{}

func (panicking) RoundTrip(*http.Request) (*http.Response, error) { panic("oh no") }
