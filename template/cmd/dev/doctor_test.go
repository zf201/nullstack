package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"

	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// scripts holds each script once, because macOS checks a new one for a while when
// it first runs. TestMain makes and removes it.
var scripts string

// program makes a program in PATH that is a short script.
func program(t *testing.T, bin, name, script string) {
	t.Helper()
	sum := sha256.Sum256([]byte(script))
	file := hex.EncodeToString(sum[:])
	if !isFile(filepath.Join(scripts, file)) {
		write(t, scripts, file, "#!/bin/sh\n"+script+"\n")
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, name)
	os.Remove(link)
	if err := errors.Join(os.Chmod(filepath.Join(scripts, file), 0o700), os.Symlink(filepath.Join(scripts, file), link)); err != nil {
		t.Fatal(err)
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

// healthy is a project in which doctor finds nothing. The tools are only scripts
// in bin, and nothing else is in PATH.
type healthy struct{ root, bin, database, env string }

func newHealthy(t *testing.T) healthy {
	t.Helper()
	return newHealthyWith(t, testkit.Database(t).Config().ConnString())
}

func newHealthyWith(t *testing.T, database string) healthy {
	t.Helper()
	h := healthy{root: t.TempDir(), bin: t.TempDir(), database: database}
	web := freePort(t)
	h.env = "ENV=development\nDATABASE_URL=" + h.database + "\nBASE_URL=http://127.0.0.1:" + web + "\nAPP_KEY=" + testKey + "\nREDIS_URL=redis://127.0.0.1:1\nSMTP_URL=\n" +
		"PORT=" + freePort(t) + "\nWEB_PORT=" + web + "\n"
	const lock = `{"packages": {"": {"name": "web"}, "node_modules/a": {"version": "1.0.0", "integrity": "x"}%s}}`
	for name, content := range map[string]string{
		"go.mod":                              "module example.com/shop\n\ngo 1.27.5\n\nrequire example.com/lib v1.2.3\n\nrequire example.com/other v1.0.0 // indirect\n",
		"cmd/dev/main.go":                     "package main\n",
		"internal/modules/orders/orders.go":   "package orders\n",
		".env":                                h.env,
		".env.example":                        h.env,
		"web/index.html":                      "<title>Bits &amp; Bobs</title>",
		"web/package.json":                    `{"engines": {"node": "^24.15.0"}, "dependencies": {"preact": "11.3.0"}, "devDependencies": {"vite": "8.0.0"}}`,
		"web/package-lock.json":               fmt.Sprintf(lock, `, "node_modules/other-system": {"version": "1.0.0", "optional": true}`),
		"web/node_modules/.package-lock.json": fmt.Sprintf(lock, ""),
		"web/node_modules/.bin/vite":          "",
	} {
		write(t, h.root, name, content)
	}
	for name, script := range map[string]string{
		"go": "echo go1.27.5", "node": "echo v24.16.0", "npm": "echo 11.12.0", "git": "echo 'git version 2.50.1 (Apple Git-155)'", "env": `shift; exec "$@"`,
		"docker": "if [ $1 = compose ]; then echo 2.40.0-desktop.1; else echo 29.0.1; fi",
	} {
		program(t, h.bin, name, script)
	}
	t.Setenv("PATH", h.bin)
	for _, name := range []string{"ENV", "DATABASE_URL", "BASE_URL", "APP_KEY", "SMTP_URL", "MAIL_API_KEY", "PORT", "WEB_PORT", "REDIS_URL", "LOG_FILE", "DOCKER_HOST",
		"BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY", "BACKUP_PG_DUMP"} {
		t.Setenv(name, "")
		os.Unsetenv(name) // restored after the test by Setenv
	}
	kinds := generatedKinds
	t.Cleanup(func() { generatedKinds = kinds })
	generatedKinds = nil
	return h
}

// setting replaces a line of .env.
func (h healthy) setting(t *testing.T, name, value string) {
	t.Helper()
	line := regexp.MustCompile(`(?m)^` + name + `=.*$`)
	write(t, h.root, ".env", line.ReplaceAllLiteralString(read(t, h.root, ".env"), name+"="+value))
}

func (h healthy) remove(t *testing.T, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(h.root, name)); err != nil {
		t.Fatal(err)
	}
}

func TestDoctorOfAHealthyProject(t *testing.T) {
	h := newHealthy(t)
	before := snapshot(t, h.root)
	code, stdout, stderr := runIn(t, h.root, "doctor")
	if code != 0 || stderr != "" || !strings.HasSuffix(stdout, "\nno problems\n") {
		t.Errorf("doctor = %d, %q\n%s", code, stderr, stdout)
	}
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n\nno problems\n"), "\n") {
		if !strings.HasPrefix(line, "✓ ") {
			t.Errorf("line %q has another mark", line)
		}
	}
	if after := snapshot(t, h.root); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Error("doctor changed the project")
	}
}

func waitLess(t *testing.T) {
	before := databaseWait
	t.Cleanup(func() { databaseWait = before })
	databaseWait = 500 * time.Millisecond
}

// ahead makes a database with a migration that no file has.
func ahead(t *testing.T) (url string) {
	t.Helper()
	pool := testkit.Database(t)
	testkit.Exec(t, pool, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)")
	return pool.Config().ConnString()
}

// wrongConstant is a mistake in settings.go. Only a list can be changed by a test.
func wrongConstant(t *testing.T) {
	t.Helper()
	before := settings.AllowedOrigins
	t.Cleanup(func() { settings.AllowedOrigins = before })
	settings.AllowedOrigins = []string{"s3cret"}
}

func TestDoctorSaysHowToRepair(t *testing.T) {
	const secret = "s3cret"
	database := testkit.Database(t).Config().ConnString() // one for all, which none changes
	for name, c := range map[string]struct {
		harm func(t *testing.T, h healthy)
		line string   // what starts the finding
		want []string // the rest of it, with the fix
		code int
	}{
		"wrong Node": {func(t *testing.T, h healthy) { program(t, h.bin, "node", "echo v23.1.0") },
			"✗ Node.js ", []string{"23.1.0", "^24.15.0", "fix: https://nodejs.org"}, 1},
		"Node between two lines": {func(t *testing.T, h healthy) { program(t, h.bin, "node", "echo v25.4.0") },
			"! Node.js ", []string{"25.4.0", "^24.15.0", "fix: https://nodejs.org"}, 0},
		"no Node": {func(t *testing.T, h healthy) { os.Remove(filepath.Join(h.bin, "node")) },
			"✗ Node.js ", []string{"not installed", "fix: https://nodejs.org"}, 1},
		"broken Node": {func(t *testing.T, h healthy) { program(t, h.bin, "node", "echo 'libuv is missing' >&2; exit 1") },
			"✗ Node.js ", []string{"does not work: libuv is missing", "fix: https://nodejs.org"}, 1},
		"old npm": {func(t *testing.T, h healthy) { program(t, h.bin, "npm", "echo 11.7.0") },
			"! npm ", []string{"11.7.0", "11.10.0", "fix: npm install --global npm@11"}, 0},
		"no git": {func(t *testing.T, h healthy) { os.Remove(filepath.Join(h.bin, "git")) },
			"! git ", []string{"fix: https://git-scm.com"}, 0},

		"no Docker, but a database": {func(t *testing.T, h healthy) { os.Remove(filepath.Join(h.bin, "docker")) },
			"! Docker ", []string{"not installed", "answers without it", "fix: https://docs.docker.com"}, 0},
		"no Docker and no database": {func(t *testing.T, h healthy) {
			os.Remove(filepath.Join(h.bin, "docker"))
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app")
		}, "✗ Docker ", []string{"not installed", "fix: https://docs.docker.com"}, 1},
		"Docker is stopped": {func(t *testing.T, h healthy) {
			program(t, h.bin, "docker", "if [ $1 = compose ]; then echo 2.40.0; else echo; echo 'Cannot connect to the Docker daemon' >&2; exit 1; fi")
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app")
		}, "✗ Docker ", []string{"does not work: Cannot connect to the Docker daemon", "fix: "}, 1},
		"old Compose": {func(t *testing.T, h healthy) {
			program(t, h.bin, "docker", "echo 2.1.0")
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app")
		}, "✗ Docker ", []string{"2.1.0", "2.1.1", "fix: https://docs.docker.com"}, 1},
		"no Compose": {func(t *testing.T, h healthy) {
			program(t, h.bin, "docker", "exit 1")
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app")
		}, "✗ Docker ", []string{"no Compose", "fix: https://docs.docker.com"}, 1},

		"no .env": {func(t *testing.T, h healthy) { h.remove(t, ".env") },
			"! .env ", []string{"missing", "fix: null db up"}, 0},
		"broken .env": {func(t *testing.T, h healthy) { write(t, h.root, ".env", h.env+"s3cret\n") },
			"✗ .env ", []string{"line 9 is not NAME=value", "fix: correct .env; .env.example explains each setting\n"}, 1},
		"broken .env is one problem": {func(t *testing.T, h healthy) { write(t, h.root, ".env", h.env+"s3cret\n") },
			"– database ", []string{"because the settings are not right"}, 1},
		"no DATABASE_URL": {func(t *testing.T, h healthy) { h.setting(t, "DATABASE_URL", "") },
			"– database ", []string{"because the settings are not right"}, 1},
		"wrong setting of the environment": {func(t *testing.T, h healthy) { t.Setenv("ENV", "s3cret") },
			"✗ .env ", []string{"ENV must be", "The environment wins over .env for ENV", "fix: unset ENV\n"}, 1},
		"line that is no setting": {func(t *testing.T, h healthy) {
			write(t, h.root, ".env", h.env+"s3cret\n")
			t.Setenv("NAME", "x")
		}, "✗ .env ", []string{"line 9 is not NAME=value", "fix: correct .env; .env.example explains each setting\n"}, 1},
		"no APP_KEY": {func(t *testing.T, h healthy) { h.setting(t, "APP_KEY", "") },
			"✗ .env ", []string{"APP_KEY is required", "fix: correct .env; .env.example explains each setting\n"}, 1},
		"wrong settings of both": {func(t *testing.T, h healthy) {
			t.Setenv("ENV", "s3cret")
			h.setting(t, "APP_KEY", "s3cret")
		}, "✗ .env ", []string{"fix: unset ENV, and correct .env; .env.example explains each setting\n"}, 1},
		"wrong setting only in the environment": {func(t *testing.T, h healthy) {
			write(t, h.root, ".env", regexp.MustCompile(`(?m)^PORT=.*\n`).ReplaceAllString(h.env, ""))
			t.Setenv("PORT", "s3cret")
		}, "✗ .env ", []string{"fix: change PORT in the environment\n"}, 1},
		"wrong constant": {func(t *testing.T, h healthy) { wrongConstant(t) },
			"✗ settings.go ", []string{"AllowedOrigins in internal/settings/settings.go: entry 1 must be", "fix: correct internal/settings/settings.go\n"}, 1},
		"wrong constant and setting": {func(t *testing.T, h healthy) {
			wrongConstant(t)
			h.setting(t, "ENV", "s3cret")
		}, "✗ .env ", []string{"ENV must be", "AllowedOrigins", "fix: correct .env; .env.example explains each setting, and correct internal/settings/settings.go\n"}, 1},
		"environment without .env": {func(t *testing.T, h healthy) {
			h.remove(t, ".env")
			t.Setenv("ENV", "test")
		}, "✗ .env ", []string{"DATABASE_URL is required", "fix: set what is missing in the environment\n"}, 1},
		"example without a key": {func(t *testing.T, h healthy) {
			h.remove(t, ".env")
			write(t, h.root, ".env.example", strings.Replace(h.env, testKey, "", 1))
		}, "! .env ", []string{"missing", "fix: null db up"}, 0},
		"wrong example": {func(t *testing.T, h healthy) {
			h.remove(t, ".env")
			write(t, h.root, ".env.example", strings.Replace(h.env, "ENV=development", "ENV=s3cret", 1))
		}, "✗ .env ", []string{"fix: correct .env.example\n"}, 1},
		"wrong login of the environment": {func(t *testing.T, h healthy) {
			t.Setenv("DATABASE_URL", regexp.MustCompile(`//[^@]*@`).ReplaceAllString(h.database, "//nobody:s3cret@"))
		}, "✗ database ", []string{"nobody", "fix: unset DATABASE_URL\n"}, 1},
		"wrong login of the example": {func(t *testing.T, h healthy) {
			h.remove(t, ".env")
			write(t, h.root, ".env.example", regexp.MustCompile(`//[^@]*@127`).ReplaceAllString(h.env, "//nobody:s3cret@127"))
		}, "✗ database ", []string{"nobody", "fix: run null db up, which makes .env, and change DATABASE_URL there\n"}, 1},
		"wrong port of the environment": {func(t *testing.T, h healthy) { t.Setenv("WEB_PORT", "s3cret") },
			"✗ WEB_PORT ", []string{"fix: unset WEB_PORT\n"}, 1},
		"port of the environment is also PORT": {func(t *testing.T, h healthy) {
			h.setting(t, "WEB_PORT", "18460")
			t.Setenv("PORT", "18460")
		}, "✗ WEB_PORT ", []string{"18460 is also PORT", "fix: unset PORT\n"}, 1},
		"wrong settings": {func(t *testing.T, h healthy) {
			h.setting(t, "ENV", "s3cret")
			h.setting(t, "APP_KEY", "s3cret")
			h.setting(t, "PORT", "s3cret")
		}, "✗ .env ", []string{"ENV must be", "\n                   APP_KEY must be", "PORT must be", "fix: correct .env; .env.example explains each setting\n"}, 1},
		"settings of the environment": {func(t *testing.T, h healthy) { t.Setenv("SMTP_URL", "smtp://a:s3cret@127.0.0.1:25") },
			"✓ .env ", []string{"valid", "The environment wins over .env for SMTP_URL"}, 0},
		"BASE_URL of another project": {func(t *testing.T, h healthy) { h.setting(t, "BASE_URL", "http://localhost:18460") },
			"✗ WEB_PORT ", []string{"BASE_URL has port 18460", "links in mails", "fix: change BASE_URL in .env\n"}, 1},
		"BASE_URL elsewhere": {func(t *testing.T, h healthy) { h.setting(t, "BASE_URL", "http://shop.localhost") },
			"✓ WEB_PORT ", nil, 0},
		"another DATABASE_URL": {func(t *testing.T, h healthy) { t.Setenv("DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/blog") },
			"✗ database ", []string{"blog on 127.0.0.1:1 in the environment", "fix: unset DATABASE_URL"}, 1},

		"stopped database": {func(t *testing.T, h healthy) {
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@127.0.0.1:1/app")
		}, "! database ", []string{"nothing answers on 127.0.0.1:1", "fix: null db up"}, 0},
		"no database on its port": {func(t *testing.T, h healthy) {
			waitLess(t)
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@"+silent(t)+"/app")
		}, "✗ database ", []string{"no Postgres answers on 127.0.0.1:", ", although a program listens there", "fix: null db up"}, 1},
		"database without TLS": {func(t *testing.T, h healthy) {
			h.setting(t, "DATABASE_URL", strings.Replace(h.database, "sslmode=disable", "sslmode=require", 1))
		}, "✗ database ", []string{"TLS", "fix: change DATABASE_URL in .env\n"}, 1},
		"database elsewhere": {func(t *testing.T, h healthy) {
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@db.example.com:5432/app")
		}, "✗ database ", []string{"only works on a local database", "fix: change DATABASE_URL in .env\n"}, 1},
		"locked database": {func(t *testing.T, h healthy) {
			waitLess(t)
			conn, err := pgx.Connect(t.Context(), h.database)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { conn.Close(context.Background()) })
			if _, err := conn.Exec(t.Context(), "BEGIN; LOCK TABLE goose_db_version"); err != nil {
				t.Fatal(err)
			}
		}, "! database ", []string{"is busy", "fix: try again in a moment\n"}, 0},
		"database that starts": {func(t *testing.T, h healthy) {
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@"+refusing(t, "57P03", "the database system is starting up")+"/app?sslmode=disable")
		}, "! database ", []string{"the database system is starting up", "fix: try again in a moment\n"}, 0},
		"full database": {func(t *testing.T, h healthy) {
			h.setting(t, "DATABASE_URL", "postgres://app:s3cret@"+refusing(t, "53300", "too many clients")+"/app?sslmode=disable")
		}, "✗ database ", []string{"it refuses: too many clients\n"}, 1},
		"no such database": {func(t *testing.T, h healthy) {
			local, err := db.ParseLocal(h.database)
			if err != nil {
				t.Fatal(err)
			}
			h.setting(t, "DATABASE_URL", strings.Replace(h.database, "/"+local.Name, "/nowhere", 1))
		}, "✗ database ", []string{`database "nowhere" does not exist`, "fix: null db reset\n"}, 1},
		"refused login": {func(t *testing.T, h healthy) {
			h.setting(t, "DATABASE_URL", regexp.MustCompile(`//[^@]*@`).ReplaceAllString(h.database, "//nobody:s3cret@"))
		}, "✗ database ", []string{"it refuses: ", "nobody", "fix: change DATABASE_URL in .env\n"}, 1},
		"pending migrations": {func(t *testing.T, h healthy) { h.setting(t, "DATABASE_URL", testkit.EmptyDatabase(t)) },
			"! migrations ", []string{"pending: 00001_base.sql, ", " more", "fix: null db migrate"}, 0},
		"database ahead of the branch": {func(t *testing.T, h healthy) { h.setting(t, "DATABASE_URL", ahead(t)) },
			"! migrations ", []string{"the local database has number 99999, which this branch does not", "fix: to keep your data, go back"}, 0},

		"wrong port": {func(t *testing.T, h healthy) { h.setting(t, "WEB_PORT", "s3cret") },
			"✗ WEB_PORT ", []string{"number from 1 to 65535", "fix: change WEB_PORT in .env\n"}, 1},
		"one port for both": {func(t *testing.T, h healthy) {
			h.setting(t, "PORT", "18460")
			h.setting(t, "WEB_PORT", "18460")
		}, "✗ WEB_PORT ", []string{"18460 is also PORT", "fix: change WEB_PORT in .env\n"}, 1},

		"no web packages": {func(t *testing.T, h healthy) { h.remove(t, "web/node_modules") },
			"✗ web packages ", []string{"not installed", "fix: npm ci --prefix web"}, 1},
		"old web package": {func(t *testing.T, h healthy) {
			write(t, h.root, "web/package-lock.json", `{"packages": {"node_modules/a": {"version": "1.0.1", "integrity": "y"}, "node_modules/@b/c": {"version": "1.0.0"}}}`)
		}, "✗ web packages ", []string{"package-lock.json: @b/c, a", "fix: npm ci --prefix web"}, 1},
		"package of another branch": {func(t *testing.T, h healthy) { write(t, h.root, "web/package-lock.json", `{"packages": {}}`) },
			"✗ web packages ", []string{"package-lock.json: a", "fix: npm ci --prefix web"}, 1},
		"other package manager": {func(t *testing.T, h healthy) { h.remove(t, "web/node_modules/.package-lock.json") },
			"✗ web packages ", []string{"cannot be compared", "fix: npm ci --prefix web"}, 1},

		"generators not built": {func(t *testing.T, h healthy) { program(t, h.bin, "env", "[ $3 != tool ]") },
			"– generated files ", []string{"not built yet", "fix: null gen"}, 0},
		"modules not downloaded": {func(t *testing.T, h healthy) {
			program(t, h.bin, "env", `[ $3 != list ] || { echo internal/goarch
echo 'go: downloading example.com/lib v1.2.3' >&2
echo 'cmd/app/app.go:3:2: example.com/lib@v1.2.3: module lookup disabled by GOPROXY=off' >&2; exit 1; }`)
		}, "– generated files ", []string{"the Go modules are not downloaded yet\n", "fix: go mod download\n"}, 0},
		"import that leads nowhere": {func(t *testing.T, h healthy) {
			program(t, h.bin, "env", "[ $3 != list ] || { echo internal/goarch; echo 'cmd/app/app.go:3:2: no required module' >&2; exit 1; }")
		}, "– generated files ", []string{"cannot load the app: cmd/app/app.go:3:2: no required module\n"}, 0},
		"old generated file": {func(t *testing.T, h healthy) {
			write(t, h.root, "api/openapi.json", "old")
			generatedKinds = []generator{{"document", func(_ context.Context, fresh string) error {
				return writeFile(filepath.Join(fresh, "api/openapi.json"), []byte("new"))
			}, openAPIFile}}
		}, "✗ generated files ", []string{"api/openapi.json is out of date", "fix: null gen"}, 1},
		"code that does not build": {func(t *testing.T, h healthy) {
			generatedKinds = []generator{{"document", func(context.Context, string) error {
				return errors.New("# example.com/shop/cmd/app\ncmd/app/x.go:1: oops\nmore")
			}, openAPIFile}}
		}, "! generated files ", []string{"cannot be compared: cmd/app/x.go:1: oops\n"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHealthyWith(t, database)
			c.harm(t, h)
			code, stdout, stderr := runIn(t, h.root, "doctor")
			if code != c.code || stderr != "" {
				t.Errorf("doctor = %d, %q; want %d\n%s", code, stderr, c.code, stdout)
			}
			finding := findingOf(stdout, c.line)
			for _, want := range c.want {
				if !strings.Contains(finding, want) {
					t.Errorf("%q has no %q in\n%s", c.line, want, stdout)
				}
			}
			if hasFix := slices.ContainsFunc(c.want, func(s string) bool { return strings.HasPrefix(s, "fix: ") }); strings.Contains(finding, "fix: ") != hasFix {
				t.Errorf("a fix is there or missing, unlike in the test:\n%s", finding)
			}
			if strings.Contains(stdout, secret) {
				t.Errorf("doctor shows a value that may be secret:\n%s", stdout)
			}
			if summary := stdout[strings.LastIndex(stdout, "\n\n")+2:]; (c.code == 0) != strings.HasPrefix(summary, "no problems") {
				t.Errorf("summary = %q with exit code %d", summary, c.code)
			}
		})
	}
}

// refusing returns the address of a Postgres that refuses everybody.
func refusing(t *testing.T, code, message string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			conn.Read(make([]byte, 1024)) // who wants to connect
			answer, _ := (&pgproto3.ErrorResponse{Severity: "FATAL", Code: code, Message: message}).Encode(nil)
			conn.Write(answer)
			conn.Close()
		}
	}()
	return l.Addr().String()
}

// silent returns the address of a server that never says anything.
func silent(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l.Addr().String()
}

// findingOf returns the finding that starts with this, with its other lines.
func findingOf(out, start string) (found string) {
	for line := range strings.Lines("\n" + out) {
		if strings.HasPrefix(line, start) || found != "" && strings.HasPrefix(line, " ") {
			found += line
		} else if found != "" {
			break
		}
	}
	return found
}

func TestDoctorSeesWhoUsesAPort(t *testing.T) {
	lsof, err := exec.LookPath("lsof")
	h := newHealthy(t)
	taken, listenErr := net.Listen("tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	defer taken.Close()
	port := strconv.Itoa(taken.Addr().(*net.TCPAddr).Port)
	h.setting(t, "PORT", port)

	if _, stdout, _ := runIn(t, h.root, "doctor"); !strings.Contains(findingOf(stdout, "! PORT "), port+" is taken") {
		t.Errorf("without lsof, want a warning:\n%s", stdout)
	}
	program(t, h.bin, "lsof", `case "$*" in *cwd*) echo p7; echo fcwd; echo n`+t.TempDir()+`;; *) echo p7; echo cblog; echo f3;; esac`)
	code, stdout, _ := runIn(t, h.root, "doctor")
	if got := findingOf(stdout, "✗ PORT "); code != 1 || !strings.Contains(got, port+" is taken by another program: blog, process 7") || !strings.Contains(got, "change PORT in .env") {
		t.Errorf("used by another program: doctor = %d\n%s", code, stdout)
	}

	// What null dev has started is stopped with it.
	program(t, h.bin, "lsof", `case "$*" in
*"-p 7 "*) echo p7; echo capp1; echo n`+h.root+`;;
*"-p 6 "*) echo p6; echo cdev-1f2e; echo n`+h.root+`;;
*) echo p7; echo R6; echo capp1;;
esac`)
	if _, stdout, _ := runIn(t, h.root, "doctor"); !strings.Contains(findingOf(stdout, "! PORT "), "fix: kill 6, or Ctrl+C where null dev runs\n") {
		t.Errorf("used by null dev:\n%s", stdout)
	}

	if err != nil {
		t.Skip("lsof is not installed")
	}
	// This test itself runs in the project's folder.
	program(t, h.bin, "lsof", "exec "+lsof+` "$@"`)
	code, stdout, _ = runIn(t, h.root, "doctor")
	if got := findingOf(stdout, "! PORT "); code != 0 || !strings.Contains(got, fmt.Sprintf("used by this project: dev.test, process %d", os.Getpid())) ||
		!strings.Contains(got, fmt.Sprintf("fix: kill %d\n", os.Getpid())) {
		t.Errorf("used by this project: doctor = %d\n%s", code, stdout)
	}
}
