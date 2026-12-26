package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	appdb "example.com/app/db"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
	"example.com/app/internal/platform/testkit"
)

// environment returns the app's settings. A project without a .env gets one,
// unless its settings come from the environment, where ENV is always set.
func environment(out io.Writer) (getenv func(string) string, err error) {
	if needsDotEnv() {
		example, err := os.ReadFile(".env.example")
		if err != nil {
			return nil, err
		}
		// Only for this user, because of the secrets in it.
		if err := createFile(".env", withAppKey(example), 0o600); err != nil {
			return nil, err
		}
		fmt.Fprintln(out, "made .env from .env.example")
	}
	return config.Environment(".env")
}

var emptyAppKey = regexp.MustCompile(`(?m)^APP_KEY=$`)

// withAppKey writes a new random key into the content of .env.example, which has none.
func withAppKey(example []byte) []byte {
	key := make([]byte, 32)
	rand.Read(key) // never fails
	return emptyAppKey.ReplaceAllLiteral(example, []byte("APP_KEY="+base64.StdEncoding.EncodeToString(key)))
}

// needsDotEnv tells a new clone from a computer such as one of CI, where all settings
// come from the environment.
func needsDotEnv() bool {
	_, set := os.LookupEnv("ENV")
	return !set && !isFile(".env")
}

// loadConfig is a variable so that a test can have what settings.go does not allow yet.
var loadConfig = config.Load

// localDatabase returns the app's settings and its database, which must be on
// this computer.
func localDatabase(out io.Writer) (config.Config, db.Local, error) {
	getenv, err := environment(out)
	if err != nil {
		return config.Config{}, db.Local{}, err
	}
	if err := refuseOtherDatabase(); err != nil {
		return config.Config{}, db.Local{}, err
	}
	cfg, err := loadConfig(getenv)
	if err != nil {
		return cfg, db.Local{}, err
	}
	local, err := db.ParseLocal(cfg.DatabaseURL)
	if err != nil {
		return cfg, local, fmt.Errorf("DATABASE_URL: %w", err)
	}
	return cfg, local, nil
}

// refuseOtherDatabase guards against a DATABASE_URL in the environment that was
// left over from another project. It would win over .env, as servers need it to,
// and lead these commands to that project's data.
func refuseOtherDatabase() error {
	theirs, ours, err := otherDatabase(".env")
	if err != nil || theirs == "" {
		return err
	}
	return fmt.Errorf("DATABASE_URL leads to two databases: %s in the environment, but %s in .env. "+
		"To use the one in .env, run: unset DATABASE_URL. To use the other one, change .env", theirs, ours)
}

// otherDatabase describes the databases of the environment and of the file, if
// these are not the same.
func otherDatabase(dotEnv string) (theirs, ours string, err error) {
	exported, set := os.LookupEnv("DATABASE_URL")
	file, err := config.ReadDotEnv(dotEnv)
	if err != nil {
		return "", "", err
	}
	own, named := file["DATABASE_URL"]
	if !set || !named || exported == own {
		return "", "", nil
	}
	theirs, ours = db.Describe(exported), db.Describe(own)
	if theirs == ours && theirs != db.Unreadable {
		return "", "", nil
	}
	return theirs, ours, nil
}

// dbUp leaves a database alone that already answers, also one that is not in Docker.
func dbUp(ctx context.Context, t *tool, _ []string) error {
	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if err := startDatabase(ctx, t.out, cfg.DatabaseURL); err != nil {
		return err
	}
	fmt.Fprintf(t.out, "%s database %s is running on %s:%s\n", fine.on(t.out), local.Name, local.Host, local.Port)
	if _, err := local.Container(ctx); err != nil {
		return nil // not the one of compose.yaml
	}
	server, err := db.ServerVersion(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	wanted, err := composeVersion()
	if err == nil && wanted != "" && wanted != strconv.Itoa(db.Major(server)) {
		finding{mark: warn, what: "version", text: fmt.Sprintf("it is Postgres %d, and compose.yaml names %s now", db.Major(server), wanted), fix: newVersion}.write(t.out)
	}
	return err
}

// newVersion is how to get another Postgres. Its files are not for the next version, so the
// data goes, and only a person decides that.
const newVersion = "docker compose down --volumes, which DELETES the data on this computer, then null db up and null db migrate"

var composeImage = regexp.MustCompile(`(?m)^\s*image:\s*["']?postgres:(\d+)`)

// composeVersion is the Postgres that compose.yaml names, or "" if it has another image.
func composeVersion() (string, error) {
	content, err := os.ReadFile("compose.yaml")
	if err != nil {
		return "", err
	}
	if found := composeImage.FindSubmatch(content); found != nil {
		return string(found[1]), nil
	}
	return "", nil
}

// startDatabase starts the container if nothing answers at url yet.
func startDatabase(ctx context.Context, out io.Writer, url string) error {
	if ping(ctx, url) != nil {
		if _, err := exec.LookPath("docker"); err != nil {
			return errors.New("the database runs in Docker, which is not installed: https://docs.docker.com/get-docker/")
		}
		done := during(out, "starting the database; the first time downloads it")
		_, err := output(ctx, "", "docker", "compose", "up", "--detach", "--wait", "postgres")
		done()
		if err != nil {
			if taken := explainTakenPort(err); taken != nil {
				return taken
			}
			if other := explainOtherVersion(ctx); other != nil {
				return other
			}
			if _, silent := ask(ctx, "docker", "version", "--format", "{{.Server.Version}}"); silent != nil {
				return fmt.Errorf("%w\nDocker does not answer. To start it: %s", err, startDocker(silent))
			}
			return err
		}
		if err := ping(ctx, url); err != nil {
			return fmt.Errorf("the container from compose.yaml runs, but DATABASE_URL does not lead to a working database in it: %w", err)
		}
	}

	// The tests may use another server than the app.
	if _, err := db.ParseLocal(testkit.ServerURL()); err != nil {
		return nil
	}
	dropped, err := testkit.DropLeftovers(ctx, testkit.ServerURL())
	if len(dropped) > 0 {
		fmt.Fprintf(out, "removed what killed test runs left: %s\n", strings.Join(dropped, ", "))
	}
	if err != nil {
		// Not a reason to go without the app's own database.
		fmt.Fprintf(out, "could not look for old test databases: %v\n", err)
	}
	return nil
}

// explainOtherVersion returns nil if the database did not start for another reason than a new
// version in compose.yaml. Both texts are from the image.
func explainOtherVersion(ctx context.Context) error {
	log, err := output(ctx, "", "docker", "compose", "logs", "--tail", "40", "postgres")
	switch {
	case err != nil:
		return nil
	case bytes.Contains(log, []byte("in 18+, these Docker images")):
		return fmt.Errorf("from version 18 on, compose.yaml needs the volume at /var/lib/postgresql, without /data at its end.\n"+
			"If there is data of an older version on this computer: %s", newVersion)
	case bytes.Contains(log, []byte("incompatible with server")):
		return fmt.Errorf("the data on this computer is from another version of Postgres than compose.yaml names now.\n"+
			"Name the old one again, or start without the data: %s", newVersion)
	}
	return nil
}

// publishedPort finds the port in Docker's error, whose wording has changed often.
var publishedPort = regexp.MustCompile(`127\.0\.0\.1:(\d+)`)

// explainTakenPort returns nil for an error with another reason.
func explainTakenPort(err error) error {
	message := err.Error()
	port := publishedPort.FindStringSubmatch(message)
	if port == nil || !strings.Contains(message, "port is already allocated") && !strings.Contains(message, "address already in use") {
		return nil
	}
	return fmt.Errorf("the database cannot start, because port %s is taken: stop the program that uses it, or change the port in compose.yaml, .env, .env.example and internal/platform/testkit/database.go", port[1])
}

// ping reports why the app could not use the database at url.
func ping(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, url)
	if err == nil {
		pool.Close()
	}
	return err
}

func dbMigrate(ctx context.Context, t *tool, _ []string) error {
	cfg, _, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	return migrate(ctx, t.out, cfg)
}

// migrate names each migration of the project, but only counts those of the job queue,
// which come with River and are not in db/migrations.
func migrate(ctx context.Context, out io.Writer, cfg config.Config) error {
	applied, err := db.Migrate(ctx, cfg.DatabaseURL, slog.New(slog.DiscardHandler))
	queue := 0
	for _, name := range applied {
		if strings.HasPrefix(name, "river ") {
			queue++
			continue
		}
		fmt.Fprintln(out, fine.on(out), name)
	}
	if queue > 0 {
		fmt.Fprintln(out, fine.on(out), count(queue, "migration")+" of the job queue")
	}
	if err == nil && len(applied) == 0 {
		fmt.Fprintln(out, "nothing to apply")
	}
	// Also after a failure, which an edited file may explain.
	if files, readErr := readMigrations(appdb.Migrations); readErr == nil && cfg.Env != "production" {
		warnChanged(ctx, out, cfg.DatabaseURL, files, true)
	}
	return err
}

// dbReset refuses everything but a local database that nobody uses: see localDatabase
// and lockProject.
func dbReset(ctx context.Context, t *tool, args []string) error {
	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if cfg.Env == "production" {
		return errors.New("null db reset never runs with ENV=production")
	}
	unlock, free := lockProject(syscall.LOCK_EX)
	if !free {
		return errors.New("null dev is running in this project, and its app would go on without its database: stop it, run null db reset again, then start it again")
	}
	defer unlock()
	if !slices.Contains(args, "--yes") {
		if !isTerminal(t.in) {
			return errors.New("null db reset deletes all data; without a terminal to ask in, it needs --yes")
		}
		if !confirm(ctx, t.in, t.out, resetQuestion(local)) {
			return errors.New("nothing was deleted")
		}
	}
	if err := db.Recreate(ctx, cfg.DatabaseURL); err != nil {
		return err
	}
	fmt.Fprintf(t.out, "%s deleted the database %s on %s:%s and made it again\n", fine.on(t.out), local.Name, local.Host, local.Port)
	if err := migrate(ctx, t.out, cfg); err != nil {
		return err
	}
	if cfg.Env != "development" || slices.Contains(args, "--empty") {
		return nil
	}
	return addSamples(ctx, t.out, cfg.DatabaseURL)
}

// flock is a variable so that a test can have a disk without locks.
var flock = syscall.Flock

// lockProject keeps null dev and null db reset apart: null dev shares the lock, and
// a reset has it alone. It is on the project's folder, so it needs no file, and it
// ends with the process, however that ends. Where locks do not work, it is free.
func lockProject(how int) (unlock func(), free bool) {
	folder, err := os.Open(".")
	if err != nil {
		return func() {}, true
	}
	if err := flock(int(folder.Fd()), how|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
		folder.Close()
		return func() {}, false
	}
	return func() { folder.Close() }, true
}

func resetQuestion(local db.Local) string {
	return fmt.Sprintf("Delete everything in the database %s on %s:%s?", local.Name, local.Host, local.Port)
}

// confirm takes only y and yes as a yes. A read cannot be stopped, so it is left
// behind when ctx ends.
func confirm(ctx context.Context, in io.Reader, out io.Writer, question string) bool {
	fmt.Fprint(out, question, " [y/N] ")
	answers := make(chan string, 1)
	go func() {
		answer, _ := bufio.NewReader(in).ReadString('\n')
		answers <- strings.ToLower(strings.TrimSpace(answer))
	}()
	select {
	case answer := <-answers:
		if c, ok := out.(*console); ok {
			c.open = false // whoever answered has ended the line
		}
		return answer == "y" || answer == "yes"
	case <-ctx.Done():
		fmt.Fprintln(out)
		return false
	}
}

// dbShell becomes psql, so that the terminal and its signals are psql's alone.
func dbShell(ctx context.Context, t *tool, _ []string) error {
	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if path, err := exec.LookPath("psql"); err == nil {
		env, err := db.ToolEnvironment(os.Environ(), cfg.DatabaseURL)
		if err != nil {
			return err
		}
		return syscall.Exec(path, []string{"psql"}, env)
	}

	docker, err := exec.LookPath("docker")
	if err != nil {
		return errors.New("neither psql nor docker is installed")
	}
	address, err := output(ctx, "", "docker", "compose", "port", "postgres", "5432")
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(string(address)); !strings.HasSuffix(got, ":"+local.Port) {
		return fmt.Errorf("psql is not installed, and the one in the container cannot be used: it runs on %s, but DATABASE_URL names port %s", got, local.Port)
	}
	args := []string{"docker", "compose", "exec"}
	if !isTerminal(t.in) {
		args = append(args, "--no-TTY")
	}
	args = append(args, "postgres", "psql", "--username", local.User, "--dbname", local.Name)
	return syscall.Exec(docker, args, os.Environ())
}
