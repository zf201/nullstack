package main

import (
	"bufio"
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

func needsDotEnv() bool {
	_, set := os.LookupEnv("ENV")
	return !set && !isFile(".env")
}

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
	cfg, err := config.Load(getenv)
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

func dbUp(ctx context.Context, t *tool, _ []string) error {
	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if err := startDatabase(ctx, t.out, cfg.DatabaseURL); err != nil {
		return err
	}
	fmt.Fprintf(t.out, "%s database %s is running on %s:%s\n", fine.on(t.out), local.Name, local.Host, local.Port)
	return nil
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
			return explainTakenPort(err)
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

// publishedPort finds the port in Docker's error, whose wording has changed often.
var publishedPort = regexp.MustCompile(`127\.0\.0\.1:(\d+)`)

func explainTakenPort(err error) error {
	message := err.Error()
	port := publishedPort.FindStringSubmatch(message)
	if port == nil || !strings.Contains(message, "port is already allocated") && !strings.Contains(message, "address already in use") {
		return err
	}
	return fmt.Errorf("the database cannot start, because port %s is taken: stop the program that uses it, or change the port in compose.yaml, .env, .env.example and internal/platform/testkit/database.go", port[1])
}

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
		warnEdited(ctx, out, cfg.DatabaseURL, files, true)
	}
	return err
}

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
	_, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	if path, err := exec.LookPath("psql"); err == nil {
		// The password is not an argument, which other users of the computer can see.
		return syscall.Exec(path, []string{"psql"}, shellEnvironment(os.Environ(), local))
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

// shellEnvironment leads psql to the database that was checked, and to no other.
// All inherited PG variables go, because some win over PGHOST: PGHOSTADDR and
// PGSERVICE.
func shellEnvironment(inherited []string, local db.Local) []string {
	env := slices.DeleteFunc(slices.Clone(inherited), func(entry string) bool { return strings.HasPrefix(entry, "PG") })
	for _, v := range [][2]string{
		{"PGHOST", local.Host}, {"PGPORT", local.Port}, {"PGUSER", local.User},
		{"PGPASSWORD", local.Password}, {"PGDATABASE", local.Name}, {"PGSSLMODE", local.SSLMode},
	} {
		if v[1] != "" {
			env = append(env, v[0]+"="+v[1])
		}
	}
	return env
}
