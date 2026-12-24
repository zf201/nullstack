package scaffold

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// archives is where GitHub has the repository at each released version.
var archives = "https://codeload.github.com/zf201/nullstack/tar.gz/refs/tags/cli/"

// transport lets a test trust the certificate of its own server.
var transport = http.DefaultTransport

const downloadTimeout = 2 * time.Minute

type limits struct {
	bytes, fileBytes int64
	files            int
}

// usual is far more than the repository has.
var usual = limits{bytes: 64 << 20, fileBytes: 8 << 20, files: 10_000}

// commitVersion is what Go calls a commit that has no tag.
var commitVersion = regexp.MustCompile(`[-.]\d{14}-[0-9a-f]{12}$`)

// FromGitHub downloads the template of a version into the folder dir. The version
// is as selfupdate.Current returns it; only a release has a template there.
func FromGitHub(ctx context.Context, version, dir string) (fs.FS, error) {
	if !strings.HasPrefix(version, "v") || commitVersion.MatchString(version) {
		return nil, errors.New("this null is not a release, so there is no template to download for it: add --from and the template folder of your copy of nullstack")
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, archives+version, nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Transport: transport, CheckRedirect: onlyHTTPS}).Do(r)
	if err != nil {
		return nil, fmt.Errorf("download the template: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("GitHub has no nullstack %s; install the newest null and try again", version)
	default:
		return nil, fmt.Errorf("download the template: GitHub answered %s", res.Status)
	}
	if err := unpack(res.Body, dir); err != nil {
		return nil, fmt.Errorf("download the template: %w", err)
	}
	return os.DirFS(dir), nil
}

func onlyHTTPS(r *http.Request, via []*http.Request) error {
	if r.URL.Scheme != "https" {
		return errors.New("GitHub leads to an address without HTTPS")
	}
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	return nil
}

var errTooLarge = errors.New("the archive is too large")

// limited fails after so many bytes, where io.LimitReader pretends to be at the end.
type limited struct {
	r    io.Reader
	left int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, errTooLarge
	}
	n, err := l.r.Read(p[:min(int64(len(p)), l.left)])
	l.left -= int64(n)
	return n, err
}

// unpack writes the template folder of an archive of the repository to dir. The
// first part of each path names the repository and the version.
func unpack(archive io.Reader, dir string) error {
	unzipped, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	content := &limited{unzipped, usual.bytes}
	entries := tar.NewReader(content)
	count, found := 0, false
	for {
		entry, err := entries.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if entry.Typeflag == tar.TypeXGlobalHeader { // holds the commit
			continue
		}
		if count++; count > usual.files {
			return errors.New("the archive has too many files")
		}
		if !fs.ValidPath(strings.TrimSuffix(entry.Name, "/")) {
			return fmt.Errorf("the archive has an entry outside its folder: %q", entry.Name)
		}
		_, inside, _ := strings.Cut(entry.Name, "/")
		name, ok := strings.CutPrefix(inside, "template/")
		if name = strings.TrimSuffix(name, "/"); !ok || name == "" {
			continue // the rest of the repository is not written anywhere
		}
		found = true
		if err := unpackEntry(root, filepath.FromSlash(name), entry, entries); err != nil {
			return err
		}
	}
	// The checksum is at the very end.
	if _, err := io.Copy(io.Discard, content); err != nil {
		return err
	}
	if !found {
		return errors.New("the archive has no template")
	}
	return nil
}

func unpackEntry(root *os.Root, name string, entry *tar.Header, content io.Reader) error {
	switch {
	case entry.Typeflag == tar.TypeDir:
		return root.MkdirAll(name, 0o755)
	case entry.Typeflag != tar.TypeReg:
		return fmt.Errorf("the archive has an entry that is neither a file nor a folder: %s", name)
	case entry.Size > usual.fileBytes:
		return fmt.Errorf("a file in the archive is too large: %s", name)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if entry.Mode&0o111 != 0 {
		mode = 0o755
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	return errors.Join(err, file.Close())
}

// FromFolder uses the template folder of a copy of nullstack. The version is the
// commit of that copy, or "unknown" if it has no repository of its own.
func FromFolder(ctx context.Context, dir string) (src fs.FS, version string, err error) {
	isTemplate := func(dir string) bool {
		mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		return err == nil && strings.HasPrefix(string(mod), "module "+templateModule+"\n")
	}
	if !isTemplate(dir) {
		if inside := filepath.Join(dir, "template"); isTemplate(inside) {
			return nil, "", fmt.Errorf("%s is not the template of nullstack, but this is: %s", dir, inside)
		}
		return nil, "", fmt.Errorf("%s is not the template folder of nullstack", dir)
	}
	if !inOwnRepository(ctx, dir) {
		return os.DirFS(dir), "unknown", ctx.Err()
	}
	version, err = git(ctx, dir, "rev-parse", "--short=12", "HEAD")
	if err != nil {
		return os.DirFS(dir), "unknown", ctx.Err()
	}
	if changes, err := git(ctx, dir, "--no-optional-locks", "status", "--porcelain", "--", "."); err == nil && changes != "" {
		version += "+changes"
	}
	return os.DirFS(dir), version, ctx.Err()
}

// inOwnRepository reports whether the repository around the template is the one of
// nullstack, and not one that somebody has put a copy into.
func inOwnRepository(ctx context.Context, template string) bool {
	root, err := git(ctx, template, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	here, err := os.Stat(template)
	if err != nil {
		return false
	}
	there, err := os.Stat(filepath.Join(root, "template"))
	if err != nil || !os.SameFile(here, there) {
		return false
	}
	mod, err := os.ReadFile(filepath.Join(root, "cli", "go.mod"))
	return err == nil && strings.HasPrefix(string(mod), "module github.com/zf201/nullstack/cli\n")
}
