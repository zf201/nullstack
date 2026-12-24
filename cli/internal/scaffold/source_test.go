package scaffold

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry = tar.Header

// archive packs entries as GitHub does. A regular file holds its Linkname.
func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	w := tar.NewWriter(zipped)
	for _, e := range entries {
		content := ""
		if e.Typeflag == tar.TypeReg {
			content, e.Linkname = e.Linkname, ""
			e.Size = int64(len(content))
		}
		if e.Mode == 0 && e.Typeflag != tar.TypeXGlobalHeader {
			e.Mode = 0o664
		}
		if err := w.WriteHeader(&e); err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, content)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	zipped.Close()
	return out.Bytes()
}

func packed(name, content string) entry {
	return entry{Typeflag: tar.TypeReg, Name: name, Linkname: content}
}

// serve stands in for GitHub, and returns the paths it was asked for.
func serve(t *testing.T, status int, body []byte) *[]string {
	t.Helper()
	var asked []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(server.Close)
	use(t, server)
	return &asked
}

// use makes server the place of the archives. Its certificate is only trusted here.
func use(t *testing.T, server *httptest.Server) {
	t.Helper()
	address, before := archives, transport
	archives, transport = server.URL+"/tags/cli/", server.Client().Transport
	t.Cleanup(func() { archives, transport = address, before })
}

func TestFromGitHub(t *testing.T) {
	script := packed("nullstack-cli-v1.2.3/template/run.sh", "#!/bin/sh")
	script.Mode = 0o775
	asked := serve(t, http.StatusOK, archive(t,
		entry{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": "5f0c"}},
		entry{Typeflag: tar.TypeDir, Name: "nullstack-cli-v1.2.3/", Mode: 0o775},
		packed("nullstack-cli-v1.2.3/README.md", "of nullstack"),
		entry{Typeflag: tar.TypeSymlink, Name: "nullstack-cli-v1.2.3/CLAUDE.md", Linkname: "README.md"},
		entry{Typeflag: tar.TypeDir, Name: "nullstack-cli-v1.2.3/template/", Mode: 0o775},
		packed("nullstack-cli-v1.2.3/template/go.mod", "module example.com/app\n"),
		packed("nullstack-cli-v1.2.3/template/web/src/App.tsx", "app"),
		script,
	))
	dir := t.TempDir()
	src, err := FromGitHub(t.Context(), "v1.2.3", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || (*asked)[0] != "/tags/cli/v1.2.3" {
		t.Errorf("asked for %q", *asked)
	}
	for name, want := range map[string]string{"go.mod": "module example.com/app\n", "web/src/App.tsx": "app"} {
		if got, err := fs.ReadFile(src, name); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	if info, err := fs.Stat(src, "run.sh"); err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("run.sh is not executable: %v", err)
	}
	if got := files(t, dir); len(got) != 3 {
		t.Errorf("files = %q, want only those of the template", got)
	}
}

func TestArchiveStaysInside(t *testing.T) {
	for name, bad := range map[string]entry{
		"dots":          packed("../../evil", "x"),
		"dots inside":   packed("n/template/../../../evil", "x"),
		"absolute":      packed("/evil", "x"),
		"link":          {Typeflag: tar.TypeSymlink, Name: "n/template/evil", Linkname: "/etc"},
		"hard link":     {Typeflag: tar.TypeLink, Name: "n/template/evil", Linkname: "n/template/go.mod"},
		"device":        {Typeflag: tar.TypeChar, Name: "n/template/evil"},
		"named pipe":    {Typeflag: tar.TypeFifo, Name: "n/template/evil"},
		"the same file": packed("n/template/go.mod", "x"),
	} {
		serve(t, http.StatusOK, archive(t, packed("n/template/go.mod", "module example.com/app\n"), bad))
		parent := t.TempDir()
		dir := filepath.Join(parent, "a", "b")
		os.MkdirAll(dir, 0o755)
		if _, err := FromGitHub(t.Context(), "v1.2.3", dir); err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(bad.Name, "n/template/")) {
			t.Errorf("%s: error = %v, want a refusal that names the entry", name, err)
		}
		for _, f := range files(t, parent) {
			if strings.Contains(f, "evil") {
				t.Errorf("%s: %s was written", name, f)
			}
		}
	}
}

func TestDownloadHasLimits(t *testing.T) {
	before := usual
	t.Cleanup(func() { usual = before })
	usual = limits{bytes: 20_000, fileBytes: 5_000, files: 4}
	many := []entry{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		many = append(many, packed("n/template/"+name, ""))
	}
	for name, c := range map[string]struct {
		entries []entry
		want    string
	}{
		"large file":                 {[]entry{packed("n/template/a", strings.Repeat("a", 5_001))}, "too large"},
		"large outside the template": {[]entry{packed("n/docs/a", strings.Repeat("a", 30_000)), packed("n/template/a", "")}, "too large"},
		"many files":                 {many, "too many"},
		"large in all": {[]entry{
			packed("n/template/a", strings.Repeat("a", 4_900)), packed("n/template/b", strings.Repeat("a", 4_900)),
			packed("n/template/c", strings.Repeat("a", 4_900)), packed("n/template/d", strings.Repeat("a", 4_900)),
		}, "too large"},
	} {
		serve(t, http.StatusOK, archive(t, c.entries...))
		if _, err := FromGitHub(t.Context(), "v1.2.3", t.TempDir()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want %q", name, err, c.want)
		}
	}
}

func TestDownloadFails(t *testing.T) {
	whole := archive(t, packed("n/template/go.mod", strings.Repeat("module example.com/app\n", 50)))
	for name, c := range map[string]struct {
		status int
		body   []byte
		want   string
	}{
		"no such tag":   {http.StatusNotFound, nil, "v1.2.3"},
		"broken server": {http.StatusBadGateway, nil, "502"},
		"cut off":       {http.StatusOK, whole[:len(whole)-9], "unexpected EOF"},
		"no archive":    {http.StatusOK, []byte("<html>"), "download"},
		"no template":   {http.StatusOK, archive(t, packed("n/README.md", "x")), "no template"},
	} {
		serve(t, c.status, c.body)
		if _, err := FromGitHub(t.Context(), "v1.2.3", t.TempDir()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want %q", name, err, c.want)
		}
	}
}

func TestOnlyReleasesAreDownloaded(t *testing.T) {
	asked := serve(t, http.StatusOK, nil)
	for _, version := range []string{"dev", "v0.0.0-20261224101500-92daf33a1b2c", "v0.1.1-0.20261224101500-92daf33a1b2c"} {
		if _, err := FromGitHub(t.Context(), version, t.TempDir()); err == nil || !strings.Contains(err.Error(), "--from") || len(*asked) > 0 {
			t.Errorf("%s = %v after asking for %q, want the flag to use and no download", version, err, *asked)
		}
	}
}

func TestRedirects(t *testing.T) {
	body := archive(t, packed("n/template/go.mod", "module example.com/app\n"))
	plainAsked := false
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		plainAsked = true
		w.Write(body)
	}))
	t.Cleanup(plain.Close)
	to := ""
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/archive" {
			w.Write(body)
			return
		}
		http.Redirect(w, r, to, http.StatusFound)
	}))
	t.Cleanup(secure.Close)
	use(t, secure)

	to = secure.URL + "/archive"
	if _, err := FromGitHub(t.Context(), "v1.2.3", t.TempDir()); err != nil {
		t.Errorf("a redirect to HTTPS: %v", err)
	}
	to = plain.URL + "/archive"
	if _, err := FromGitHub(t.Context(), "v1.2.3", t.TempDir()); err == nil || !strings.Contains(err.Error(), "HTTPS") || plainAsked {
		t.Errorf("a redirect to HTTP = %v, asked there: %t; want a refusal", err, plainAsked)
	}
	to = secure.URL + "/again"
	if _, err := FromGitHub(t.Context(), "v1.2.3", t.TempDir()); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("endless redirects = %v, want an end", err)
	}
}

func TestFromFolder(t *testing.T) {
	gitConfig(t, identity)
	repository := t.TempDir()
	template := filepath.Join(repository, "template")
	if err := os.CopyFS(template, small()); err != nil {
		t.Fatal(err)
	}
	_, version, err := FromFolder(t.Context(), template)
	if err != nil || version != "unknown" {
		t.Errorf("version without git = %q, %v; want unknown", version, err)
	}

	gitOutput(t, repository, "init", "--quiet")
	gitOutput(t, repository, "add", "--all")
	gitOutput(t, repository, "commit", "--quiet", "-m", "not of nullstack")
	if _, version, _ = FromFolder(t.Context(), template); version != "unknown" {
		t.Errorf("version in another repository = %q, want unknown", version)
	}
	write(t, filepath.Join(repository, "cli", "go.mod"), "module github.com/zf201/nullstack/cli\n")
	gitOutput(t, repository, "add", "--all")
	gitOutput(t, repository, "commit", "--quiet", "-m", "x")
	commit := gitOutput(t, repository, "rev-parse", "--short=12", "HEAD")
	if _, version, _ = FromFolder(t.Context(), template); version != commit {
		t.Errorf("version = %q, want the commit %s", version, commit)
	}
	write(t, filepath.Join(template, "new.txt"), "")
	if _, version, _ = FromFolder(t.Context(), template); version != commit+"+changes" {
		t.Errorf("version = %q, want the commit and that there are changes", version)
	}

	// A copy of nullstack without its own .git, in somebody's repository.
	inner := filepath.Join(repository, "third_party", "nullstack")
	if err := os.CopyFS(filepath.Join(inner, "template"), small()); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inner, "cli", "go.mod"), "module github.com/zf201/nullstack/cli\n")
	if _, version, _ = FromFolder(t.Context(), filepath.Join(inner, "template")); version != "unknown" {
		t.Errorf("version of a copy in another repository = %q, want unknown", version)
	}

	for _, wrong := range []string{t.TempDir(), filepath.Join(repository, "missing")} {
		if _, _, err := FromFolder(t.Context(), wrong); err == nil || !strings.Contains(err.Error(), wrong) {
			t.Errorf("FromFolder(%s) = %v, want a refusal that names the folder", wrong, err)
		}
	}
	if _, _, err := FromFolder(t.Context(), repository); err == nil || !strings.Contains(err.Error(), template) {
		t.Errorf("FromFolder of the repository = %v, want the folder that is meant", err)
	}
}
