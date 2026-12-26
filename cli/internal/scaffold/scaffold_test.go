package scaffold

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// templateFolder is the real template. It is outside this module, so go test does
// not notice its changes: use go test -count=1.
const templateFolder = "../../../template"

// TestMain keeps the settings of git on this computer out of the tests.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "scaffold-test-")
	if err != nil {
		panic(err)
	}
	cache, err := exec.Command("go", "env", "GOCACHE").Output() // below the home folder
	if err != nil {
		panic(err)
	}
	os.Setenv("GOCACHE", strings.TrimSpace(string(cache)))
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GIT_") || name == "EMAIL" {
			os.Unsetenv(name)
		}
	}
	os.Setenv("HOME", home)
	os.Setenv("XDG_CONFIG_HOME", home)
	os.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// gitConfig replaces the user's settings of git for one test.
func gitConfig(t *testing.T, content string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "gitconfig")
	write(t, file, content)
	t.Setenv("GIT_CONFIG_GLOBAL", file)
}

const identity = "[user]\n\tname = Ana\n\temail = ana@example.com\n"

func write(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, parts ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// small is a template with little in it.
func small() fstest.MapFS {
	return fstest.MapFS{
		"go.mod":              {Data: []byte("module example.com/app\n\ngo 1.26.0\n")},
		"cmd/dev/main.go":     {Data: []byte("package main\n")},
		"compose.yaml":        {Data: []byte("name: \"nullstack-nullapp\"\n# \"nullapp-password\" \"127.0.0.1:55432:5432\" \"127.0.0.1:55379:6379\"\n")},
		".env.example":        {Data: []byte("ENV=development\nPORT=8080\nBASE_URL=http://127.0.0.1:5173\nWEB_PORT=5173\nDATABASE_URL=postgres://nullapp:nullapp-password@127.0.0.1:55432/nullapp\nAPP_KEY=\n")},
		".gitignore":          {Data: []byte(".env\n")},
		"web/package.json":    {Data: []byte(`{"engines": {"node": ">=1.0.0"}}`)},
		"web/dist/.gitkeep":   {},
		"internal/a/a.go":     {Data: []byte("package a\n")},
		"internal/zzz/zzz.go": {Data: []byte("package zzz\n")},
	}
}

// create makes a project in a new folder and returns it.
func create(t *testing.T, src fs.FS, o Options) (dir string, notes []string) {
	t.Helper()
	if o.Dir == "" {
		o.Dir = filepath.Join(t.TempDir(), o.Name)
	}
	if o.Version == "" {
		o.Version = "v1.2.3"
	}
	made, err := Create(t.Context(), src, o)
	if err != nil {
		t.Fatalf("Create(%+v): %v", o, err)
	}
	return o.Dir, append(made.Git, made.Tools...)
}

// files returns the paths of all files below dir, without those of git.
func files(t *testing.T, dir string) (found []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		name, err := filepath.Rel(dir, path)
		found = append(found, filepath.ToSlash(name))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func onlyEntry(t *testing.T, folder string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("the folder holds %q, want %q", got, want)
	}
}

// leftover matches what belongs to the template alone, also in the forms that
// Create does not know, such as NULL_APP or a port without its host.
var leftover = regexp.MustCompile(`(?i)null[^a-z0-9]?app|example\.com/app\b|\b(55432|55379)\b|PORT=(8080|5173)|BASE_URL=.*:5173|nullstack`)

// Where the word nullstack is right in a project.
var ofNullstack = map[string][]string{
	"compose.yaml":                          {`name: "nullstack-demo-shop-`},
	"cmd/dev/backup.go":                     {`projectID = "nullstack-demo-shop-`},
	"cmd/app/users_test.go":                 {`"nullstack-demo-shop-`},
	"internal/modules/users/http.go":        {`return "nullstack-demo-shop-`},
	"internal/modules/users/signin_test.go": {`"nullstack-demo-shop-`},
	"cmd/dev/packages.go":                   {`"User-Agent", "nullstack"`},
	"cmd/dev/packages_test.go":              {`User-Agent`},
	"README.md":                             {`github.com/zf201/nullstack/`},
	"cmd/app/mail.go":                       {`github.com/zf201/nullstack/`},
	"cmd/dev/unsafe.go":                     {`github.com/zf201/nullstack/`},
	"cmd/dev/about.go":                      {`"` + versionFile + `"`, `json:"nullstack"`, `row("nullstack", `},
	"cmd/dev/main.go":                       {`"nullstack "+strings.TrimPrefix(madeFrom()`},
	"cmd/dev/about_test.go":                 {`"` + versionFile + `"`, `"nullstack"`},
}

func TestNothingOfTheTemplateIsLeft(t *testing.T) {
	src, _, err := FromFolder(t.Context(), templateFolder)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := create(t, src, Options{Name: "demo-shop", Module: "github.com/ana/demo-shop"})
	for _, file := range files(t, dir) {
		if file == versionFile {
			continue
		}
		for i, line := range strings.Split(read(t, dir, file), "\n") {
			found := leftover.FindString(line)
			isRight := func(part string) bool { return strings.Contains(line, part) }
			if found == "" || found == "nullstack" && slices.ContainsFunc(ofNullstack[file], isRight) {
				continue
			}
			t.Errorf("%s:%d still has %q of the template, which names.go should replace, or the template should not have: %s", file, i+1, found, strings.TrimSpace(line))
		}
		if found := leftover.FindString(file); found != "" {
			t.Errorf("the path %s still has %q of the template", file, found)
		}
	}
}

func TestCreateRenames(t *testing.T) {
	src, _, err := FromFolder(t.Context(), templateFolder)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := create(t, src, Options{Name: "demo-shop", Module: "github.com/ana/demo-shop"})
	own := identityOf(t, dir)
	address := fmt.Sprintf("postgres://demo_shop:%s@127.0.0.1:%s/demo_shop?sslmode=disable", own.password, own.postgres)
	for file, wants := range map[string][]string{
		"go.mod":         {"module github.com/ana/demo-shop\n"},
		"tools/go.mod":   {"module github.com/ana/demo-shop/tools\n"},
		"cmd/app/app.go": {`"github.com/ana/demo-shop/internal/platform/config"`},
		".golangci.yml":  {`"github.com/ana/demo-shop/internal/modules"`, `"github.com/ana/demo-shop/"`},
		".env.example": {"DATABASE_URL=" + address + "\n", "REDIS_URL=redis://127.0.0.1:" + own.redis,
			"\nPORT=" + own.api + "\n", "\nWEB_PORT=" + own.web + "\n", "\nBASE_URL=http://127.0.0.1:" + own.web + "\n"},
		"internal/settings/settings.go":         {`MailFrom = "Demo Shop <app@example.com>"`, `BackupName = "demo_shop"`},
		"internal/modules/users/http.go":        {`"` + own.compose + `_"`},
		"compose.yaml":                          {`POSTGRES_USER: "demo_shop"`, `POSTGRES_DB: "demo_shop"`, `POSTGRES_PASSWORD: "` + own.password + `"`},
		"web/index.html":                        {"<title>Demo Shop</title>"},
		versionFile:                             {"v1.2.3\n"},
		"internal/platform/testkit/database.go": {`"` + address + `"`, `"demo_shop__test_"`, `"demo_shop__template_"`},
	} {
		content := read(t, dir, file)
		for _, want := range wants {
			if !strings.Contains(content, want) {
				t.Errorf("%s has no %q", file, want)
			}
		}
	}
	key := regexp.MustCompile(`(?m)^APP_KEY=[A-Za-z0-9+/]{43}=$`)
	if got := read(t, dir, ".env"); !key.MatchString(got) || key.ReplaceAllString(got, "APP_KEY=") != read(t, dir, ".env.example") {
		t.Errorf(".env = %q, want a copy of .env.example with a key", got)
	}
	info, err := os.Stat(filepath.Join(dir, ".env"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf(".env has mode %v, %v; want it for this user only", info.Mode(), err)
	}
}

// ownIdentity is what keeps a project apart from all others.
type ownIdentity struct{ compose, password, postgres, redis, api, web string }

func identityOf(t *testing.T, dir string) ownIdentity {
	t.Helper()
	compose := read(t, dir, "compose.yaml")
	one := func(content, expression string) string {
		found := regexp.MustCompile(expression).FindStringSubmatch(content)
		if found == nil {
			t.Fatalf("%s is not in %q", expression, content)
		}
		return found[1]
	}
	env := read(t, dir, ".env")
	return ownIdentity{
		compose:  one(compose, `(?m)^name: "(\S+)"$`),
		password: one(env, `(?m)^DATABASE_URL=postgres://\w+:(\w+)@`),
		postgres: one(compose, `"127\.0\.0\.1:(\d+):5432"`),
		redis:    one(compose, `"127\.0\.0\.1:(\d+):6379"`),
		api:      one(env, `(?m)^PORT=(\d+)$`),
		web:      one(env, `(?m)^WEB_PORT=(\d+)$`),
	}
}

// Otherwise the second one would take over the container and the data of the first.
func TestProjectsOfTheSameNameAreSeparate(t *testing.T) {
	seen := map[string]bool{}
	for range 2 {
		dir, _ := create(t, small(), Options{Name: "shop"})
		own := identityOf(t, dir)
		if !regexp.MustCompile(`^nullstack-shop-[0-9a-f]{6}$`).MatchString(own.compose) {
			t.Errorf("compose name = %q, want the name and a suffix", own.compose)
		}
		if len(own.password) < 20 {
			t.Errorf("password = %q, want a random one", own.password)
		}
		for _, value := range []string{own.compose, own.password, own.postgres, own.redis, own.api, own.web} {
			if seen[value] {
				t.Errorf("both projects have %s", value)
			}
			seen[value] = true
		}
	}
}

func TestEveryFileOfTheTemplateIsThere(t *testing.T) {
	out, err := exec.Command("git", "-C", templateFolder, "ls-files", "-z").Output()
	if err != nil {
		t.Skip("not a clone of the repository")
	}
	src, _, err := FromFolder(t.Context(), templateFolder)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := create(t, src, Options{Name: "shop"})
	got := files(t, dir)
	for _, file := range strings.Split(strings.Trim(string(out), "\x00"), "\x00") {
		if _, err := os.Stat(filepath.Join(templateFolder, file)); err == nil && !slices.Contains(got, file) {
			t.Errorf("%s is missing in the project", file)
		}
	}
}

// An import path sorts and aligns differently than the template's.
func TestGoFilesStayFormatted(t *testing.T) {
	src, _, err := FromFolder(t.Context(), templateFolder)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []Options{{Name: "app"}, {Name: "a" + strings.Repeat("-long", 6) + "-name"}} {
		dir, _ := create(t, src, o)
		found := 0
		for _, file := range files(t, dir) {
			if filepath.Ext(file) != ".go" {
				continue
			}
			found++
			content := []byte(read(t, dir, file))
			if want, err := format.Source(content); err != nil || !bytes.Equal(content, want) {
				t.Errorf("%s: %s is not formatted (%v)", o.Name, file, err)
			}
		}
		if found == 0 {
			t.Error("the project has no Go files")
		}
	}
}

// Postgres cuts names off after 63 bytes, so that two of them could be the same.
func TestLongNamesLeaveRoomForTestDatabases(t *testing.T) {
	src := small()
	src["a.go"] = &fstest.MapFile{Data: []byte("package a\n\nconst (\n\ta = \"nullapp__test_\"\n\tb = \"nullapp__template_\"\n)\n")}
	seen := map[string]bool{}
	for _, name := range []string{"a" + strings.Repeat("x", 38) + "1", "a" + strings.Repeat("x", 38) + "2"} {
		dir, _ := create(t, src, Options{Name: name})
		prefixes := regexp.MustCompile(`"(\w+)__(test|template)_"`).FindAllStringSubmatch(read(t, dir, "a.go"), -1)
		if len(prefixes) != 2 || prefixes[0][1] != prefixes[1][1] || len(prefixes[0][1]) > 30 || seen[prefixes[0][1]] {
			t.Errorf("prefixes = %q, want one of its own of at most 30 bytes", prefixes)
			continue
		}
		seen[prefixes[0][1]] = true
	}
}

func TestBadNames(t *testing.T) {
	parent := t.TempDir()
	t.Chdir(parent)
	for name, reason := range map[string]string{
		"":                      "lower-case",
		"My App":                "lower-case",
		"../x":                  "lower-case",
		"-x":                    "lower-case",
		"shop-":                 "lower-case",
		"ab":                    "3 to 40",
		"1shop":                 "Start with a letter",
		"shop_one":              "lower-case",
		"shop--one":             "lower-case", // see testPrefix
		strings.Repeat("a", 41): "3 to 40",
		"postgres":              "Postgres",
		"template1":             "Postgres",
		"public":                "Postgres",
		"none":                  "Postgres",
		"pg-shop":               "Postgres",
		"nullapp":               "template",
		"internal":              "--module",
		"time":                  "--module",
		"cmd":                   "--module",
		"all":                   "--module",
		"con":                   "Windows",
		"com1":                  "Windows",
		"lpt9":                  "Windows",
	} {
		o := Options{Name: name, Version: "v1.2.3"}
		if err := o.Check(); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("Check(%q) = %v, want a refusal with %q", name, err, reason)
		}
		if _, err := Create(t.Context(), small(), o); err == nil {
			t.Errorf("Create(%q) made a project", name)
		}
	}
	onlyEntry(t, parent)
	if err := (Options{Name: "aux"}).Check(); err == nil || strings.Contains(err.Error(), "/aux") {
		t.Errorf("Check(aux) = %v, want no path suggested that Go refuses too", err)
	}
}

func TestUsualWordsAreNames(t *testing.T) {
	for _, name := range []string{"app", "test", "user", "order", "select", "null", "true", "main", "web", "customers", "con-shop", "com10", "lpt"} {
		if err := (Options{Name: name}).Check(); err != nil {
			t.Errorf("Check(%q) = %v", name, err)
		}
	}
	for _, name := range []string{"internal", "time", "all"} {
		if err := (Options{Name: name, Module: "github.com/ana/" + name}).Check(); err != nil {
			t.Errorf("Check(%q with a module path) = %v", name, err)
		}
	}
}

// A package of the project could have the path of one of these, now or in a later
// version of Go.
func TestStandardLibraryIsKnown(t *testing.T) {
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(strings.TrimSpace(string(root)), "src"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && (Options{Name: "shop", Module: e.Name() + "/shop"}).Check() == nil {
			t.Errorf("the module path %s/shop is accepted, but %s is a package of Go", e.Name(), e.Name())
		}
	}
}

func TestModulePaths(t *testing.T) {
	for _, module := range []string{"shop", "github.com/ana/shop", "git.example.com/a_b/shop.go/v2", "Example.com"} {
		if err := (Options{Name: "shop", Module: module}).Check(); err != nil {
			t.Errorf("module %q is refused: %v", module, err)
		}
	}
	for _, module := range []string{
		" ", "a b", ".shop", "/shop", "shop/", "a//b", "a/../b", "a/./b", "../shop", "a/.b", "a/b.", "-shop", "a\\b", "šop",
		"a\"b", "a\nb", "https://github.com/ana/shop", "a@v1", strings.Repeat("a", 201), "internal/shop", "github.com/vendor/shop",
		"github.com/ana/con", "NUL/shop", "github.com/Aux.go/shop", "github.com/ana/com1.x.y", "a/lpt9", "a/prn",
	} {
		if err := (Options{Name: "shop", Module: module}).Check(); err == nil || !strings.Contains(err.Error(), "module") {
			t.Errorf("module %q = %v, want a refusal", module, err)
		}
	}
}

func TestPorts(t *testing.T) {
	always := func(int) bool { return true }
	seen := map[int]bool{}
	for i := range 2000 {
		name := fmt.Sprintf("shop-%d", i)
		got, err := ports(name, always)
		if err != nil {
			t.Fatal(err)
		}
		if again, _ := ports(name, always); got != again {
			t.Fatalf("%s gets ports %d and then %d", name, got, again)
		}
		own := map[int]bool{}
		for _, port := range got {
			// Browsers refuse some ports, all of them below 10081.
			if port < 10081 || port >= 32768 || slices.Contains(commonPorts, port) {
				t.Errorf("%s gets port %d", name, port)
			}
			own[port] = true
		}
		if len(own) != len(got) {
			t.Errorf("%s gets a port twice: %d", name, got)
		}
		seen[got[0]] = true
	}
	if len(seen) < 1200 {
		t.Errorf("2000 names share %d groups of ports", len(seen))
	}

	first, _ := ports("shop", always)
	for _, taken := range first {
		got, err := ports("shop", func(port int) bool { return port != taken })
		if err != nil || slices.Contains(got[:], taken) || slices.Max(got[:]) >= 32768 {
			t.Errorf("with %d taken, the ports are %d, %v", taken, got, err)
		}
	}
	if _, err := ports("shop", func(int) bool { return false }); err == nil {
		t.Error("no error although every port is taken")
	}
}

func TestTakenPortIsNotFree(t *testing.T) {
	for _, address := range []string{"127.0.0.1:0", "0.0.0.0:0"} {
		listener, err := net.Listen("tcp4", address)
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if portIsFree(port) {
			t.Errorf("port %d is free, although a program listens on %s", port, listener.Addr())
		}
		listener.Close()
		if !portIsFree(port) {
			t.Errorf("port %d is taken, although nothing listens", port)
		}
	}
}

func TestCreateRefusesExistingFolder(t *testing.T) {
	parent := t.TempDir()
	write(t, filepath.Join(parent, "full", "mine.txt"), "mine")
	write(t, filepath.Join(parent, "file"), "mine")
	write(t, filepath.Join(parent, "real", "x"), "")
	os.Remove(filepath.Join(parent, "real", "x"))
	if err := os.Symlink("real", filepath.Join(parent, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"full", "file", "link"} {
		_, err := Create(t.Context(), small(), Options{Name: name, Dir: filepath.Join(parent, name), Version: "v1.2.3"})
		if err == nil || !strings.Contains(err.Error(), "exists") {
			t.Errorf("Create in %s = %v, want a refusal", name, err)
		}
	}
	onlyEntry(t, parent, "file", "full", "link", "real")
	onlyEntry(t, filepath.Join(parent, "full"), "mine.txt")
	onlyEntry(t, filepath.Join(parent, "real"))
}

func TestCreateUsesAnEmptyFolder(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "shop")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	create(t, small(), Options{Name: "shop", Dir: dir})
	if got := read(t, dir, "go.mod"); !strings.HasPrefix(got, "module shop\n") {
		t.Errorf("go.mod = %q, want the module shop", got)
	}
	onlyEntry(t, parent, "shop")
}

// hooked calls opened before each file of the template is opened.
type hooked struct {
	fs.FS
	opened func(name string) error
}

func (h hooked) Open(name string) (fs.File, error) {
	if err := h.opened(name); err != nil {
		return nil, err
	}
	return h.FS.Open(name)
}

// Otherwise the copy would contain itself, without an end.
func TestCreateInsideTheTemplate(t *testing.T) {
	template := t.TempDir()
	if err := os.CopyFS(template, small()); err != nil {
		t.Fatal(err)
	}
	src, _, err := FromFolder(t.Context(), template)
	if err != nil {
		t.Fatal(err)
	}
	// The copy would grow for as long as this allows.
	src = hooked{src, func(name string) error {
		if strings.Count(name, "shop") > 1 {
			return errors.New("copies its own copy: " + name)
		}
		return nil
	}}
	dir, _ := create(t, src, Options{Name: "shop", Dir: filepath.Join(template, "shop")})
	want := append(slices.Collect(maps.Keys(small())), ".env", versionFile)
	slices.Sort(want)
	got := files(t, dir)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestCreateCleansUpOnFailure(t *testing.T) {
	broken := errors.New("disk on fire")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for name, c := range map[string]struct {
		ctx    context.Context
		opened func() error
		want   error
	}{
		"failure": {t.Context(), func() error { return broken }, broken},
		"stopped": {ctx, func() error { cancel(); return nil }, context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			for _, exists := range []bool{false, true} {
				parent := t.TempDir()
				var left []string
				if exists {
					os.Mkdir(filepath.Join(parent, "shop"), 0o755)
					left = []string{"shop"}
				}
				seen := false
				src := hooked{small(), func(file string) error {
					if file != "internal/zzz/zzz.go" {
						return nil
					}
					entries, _ := os.ReadDir(parent)
					seen = len(entries) > len(left)
					return c.opened()
				}}
				_, err := Create(c.ctx, src, Options{Name: "shop", Dir: filepath.Join(parent, "shop"), Version: "v1.2.3"})
				if !errors.Is(err, c.want) {
					t.Errorf("Create = %v, want %v", err, c.want)
				}
				if !seen && (name == "failure" || !exists) {
					t.Error("nothing was written yet when it failed, so this proves nothing")
				}
				onlyEntry(t, parent, left...)
			}
		})
	}
}

func TestLocalFilesNotCopied(t *testing.T) {
	src := small()
	src[".gitignore"] = &fstest.MapFile{Data: []byte("# builds\n.env\n/app\n*.tmp\ncache/\n")}
	src["web/.gitignore"] = &fstest.MapFile{Data: []byte("/dist/*\n!/dist/.gitkeep\n/out.txt\n")}
	kept := slices.Sorted(maps.Keys(src))
	for _, file := range []string{"cmd/app/main.go", "docs/out.txt", "docs/cache"} {
		src[file] = &fstest.MapFile{}
		kept = append(kept, file)
	}
	for _, file := range []string{
		".env", ".env.local", "web/.env", ".git/config", "node_modules/x/index.js", "web/node_modules/x/.gitignore",
		"web/dist/index.html", "web/dist/assets/a.js", "logs/app.log", "app.log", "app", "a.tmp", "docs/b.tmp",
		"internal/cache/x", "web/out.txt", "web/coverage/index.html", ".DS_Store",
	} {
		src[file] = &fstest.MapFile{Data: []byte("local")}
	}
	dir, _ := create(t, src, Options{Name: "shop"})
	want := append(kept, ".env", versionFile)
	slices.Sort(want)
	got := files(t, dir)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("files = %q\nwant %q", got, want)
	}
	if strings.Contains(read(t, dir, ".env"), "local") {
		t.Error(".env is the one of the template's developer")
	}
}

func TestUnknownIgnoreRuleIsReported(t *testing.T) {
	src := small()
	src[".gitignore"] = &fstest.MapFile{Data: []byte("a/**/b\n")}
	_, err := Create(t.Context(), src, Options{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop"), Version: "v1.2.3"})
	if err == nil || !strings.Contains(err.Error(), "a/**/b") {
		t.Errorf("Create = %v, want the rule that it does not know", err)
	}
}

func TestOnlyRegularFiles(t *testing.T) {
	parent := t.TempDir()
	template := filepath.Join(parent, "template")
	if err := os.CopyFS(template, small()); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(template, "run.sh"), "#!/bin/sh\n")
	os.Chmod(filepath.Join(template, "run.sh"), 0o755)
	src, _, err := FromFolder(t.Context(), template)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := create(t, src, Options{Name: "shop"})
	for file, want := range map[string]bool{"run.sh": true, "go.mod": false} {
		info, err := os.Stat(filepath.Join(dir, file))
		if err != nil || info.Mode()&0o100 != 0 != want {
			t.Errorf("%s has mode %v, %v; want it executable: %t", file, info.Mode(), err, want)
		}
	}

	if err := os.Symlink("/etc/hosts", filepath.Join(template, "hosts")); err != nil {
		t.Fatal(err)
	}
	_, err = Create(t.Context(), src, Options{Name: "shop", Dir: filepath.Join(parent, "shop"), Version: "v1.2.3"})
	if err == nil || !strings.Contains(err.Error(), "hosts") {
		t.Errorf("Create with a link = %v, want a refusal that names it", err)
	}
	onlyEntry(t, parent, "template")
}

func TestOnlyTheTemplateIsASource(t *testing.T) {
	src := small()
	src["go.mod"] = &fstest.MapFile{Data: []byte("module other\n")}
	_, err := Create(t.Context(), src, Options{Name: "shop", Dir: filepath.Join(t.TempDir(), "shop"), Version: "v1.2.3"})
	if err == nil || !strings.Contains(err.Error(), "template") {
		t.Errorf("Create from another project = %v, want a refusal", err)
	}
}

// ownWorkflow runs the checks of nullstack itself.
const ownWorkflow = "../../../.github/workflows/ci.yml"

func TestProjectsHaveAWorkflow(t *testing.T) {
	src, _, err := FromFolder(t.Context(), templateFolder)
	if err != nil {
		t.Fatal(err)
	}
	gitConfig(t, identity+"[core]\n\texcludesFile = "+filepath.Join(t.TempDir(), "ignore")+"\n")
	dir, _ := create(t, src, Options{Name: "demo-shop", Module: "github.com/ana/demo-shop"})
	const file = ".github/workflows/ci.yml"
	if committed, err := git(t.Context(), dir, "ls-files", ".github"); err != nil || committed != file {
		t.Errorf("git has %q, %v; want %s only", committed, err, file)
	}
	workflow := read(t, dir, file)

	for _, want := range []string{
		"go run ./cmd/dev check\n", "govulncheck", "image: postgres:",
		"\npermissions:\n  contents: read\n\n", "\nconcurrency:\n", "persist-credentials: false",
	} {
		if !strings.Contains(workflow, want) {
			t.Errorf("the workflow has no %q", want)
		}
	}
	// It has to work in a new repository, where nobody has set anything.
	for _, unwanted := range []string{"secrets.", "vars.", "template/", "cli/", "write", "pull_request_target"} {
		if strings.Contains(workflow, unwanted) {
			t.Errorf("the workflow has %q", unwanted)
		}
	}
	jobs, limits := regexp.MustCompile(`(?m)^    runs-on: `), regexp.MustCompile(`(?m)^    timeout-minutes: \d+$`)
	if n, limited := len(jobs.FindAllString(workflow, -1)), len(limits.FindAllString(workflow, -1)); n == 0 || n != limited {
		t.Errorf("%d of %d jobs have a time limit", limited, n)
	}

	// The same versions as here, so that one update is not forgotten in the other.
	own := read(t, ownWorkflow)
	uses := regexp.MustCompile(`(?m)uses: .*$|govulncheck@v[0-9.]+|node-version: .*$`).FindAllString(workflow, -1)
	if len(uses) < 4 {
		t.Errorf("found only %q", uses)
	}
	for _, use := range uses {
		if strings.HasPrefix(use, "uses:") && !regexp.MustCompile(`@[0-9a-f]{40} # v\d`).MatchString(use) {
			t.Errorf("%q is not pinned to a commit", use)
		}
		if !strings.Contains(own, use+"\n") {
			t.Errorf("%q is not in the workflow of nullstack", use)
		}
	}
}
