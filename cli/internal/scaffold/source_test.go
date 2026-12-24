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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(server.Close)
	before := archives
	archives = server.URL + "/tags/cli/"
	t.Cleanup(func() { archives = before })
	return &asked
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
	for version, want := range map[string]bool{
		"v0.1.0": true, "v1.20.3": true, "v0.2.0-rc.1": true,
		"": false, "(devel)": false, "v0.0.0-20261224101500-92daf33a1b2c": false, "v0.1.1-0.20261224101500-92daf33a1b2c": false,
		"v0.2.0-rc.1.0.20261224101500-92daf33a1b2c": false, "v0.1.0+dirty": false, "v1": false, "v1.0.0/../x": false,
	} {
		if got := IsRelease(version); got != want {
			t.Errorf("IsRelease(%q) = %t, want %t", version, got, want)
		}
	}
	asked := serve(t, http.StatusOK, nil)
	if _, err := FromGitHub(t.Context(), "(devel)", t.TempDir()); err == nil || !strings.Contains(err.Error(), "--from") || len(*asked) > 0 {
		t.Errorf("a local build = %v after asking for %q, want the flag to use and no download", err, *asked)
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
	gitOutput(t, repository, "commit", "--quiet", "-m", "x")
	commit := gitOutput(t, repository, "rev-parse", "--short=12", "HEAD")
	if _, version, _ = FromFolder(t.Context(), template); version != commit {
		t.Errorf("version = %q, want the commit %s", version, commit)
	}
	write(t, filepath.Join(template, "new.txt"), "")
	if _, version, _ = FromFolder(t.Context(), template); version != commit+"+changes" {
		t.Errorf("version = %q, want the commit and that there are changes", version)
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
