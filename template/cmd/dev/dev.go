package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"time"

	"example.com/app/internal/settings"
)

const (
	// scanEvery is how often dev looks for changed files. It builds once two looks
	// in a row find the same, so that files saved together give one build.
	scanEvery = 300 * time.Millisecond
	// stopGrace is longer than the app takes at most to stop by itself.
	stopGrace = settings.ShutdownTimeout + settings.JobShutdownTimeout + settings.JobInterruptTimeout +
		settings.DatabaseCloseTimeout + time.Second
)

func dev(ctx context.Context, t *tool, _ []string) error {
	getenv, err := environment(t.out)
	if err != nil {
		return err
	}
	cfg, _, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	web, err := webPort(getenv)
	if err != nil {
		return err
	}
	if err := errors.Join(nodeModules(), portFree("PORT", cfg.Port), portFree("WEB_PORT", web)); err != nil {
		return err
	}
	lock, err := lockProject(syscall.LOCK_SH)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errors.New("null db reset is running in this project, start null dev when it has ended")
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := startDatabase(ctx, t.out, cfg.DatabaseURL); err != nil {
		return err
	}
	bin, err := os.MkdirTemp("", "dev-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(bin)

	out, ok := t.out.(*console)
	if !ok {
		out = &console{w: t.out}
	}
	apiOut, webOut := out.labelled("api"), out.labelled("web")
	now := make(chan struct{}) // closed by a second Ctrl+C

	api := &apiServer{out: apiOut, bin: bin, grace: stopGrace}
	if cfg.Env != "production" {
		api.database = cfg.DatabaseURL
	}
	built := scan(".")
	api.rebuild(ctx, now)
	defer api.stop(now)
	vite, err := startIn("web", webOut, "node_modules/.bin/vite", "--clearScreen", "false")
	if err != nil {
		return err
	}
	defer func() { // before the API, which may still finish some work
		vite.stop(5*time.Second, now)
		webOut.flush()
	}()
	go announce(ctx, out, web)
	go func() {
		<-ctx.Done()
		closeAtSecondSignal(now)
	}()

	seen := built
	for ticks := time.Tick(scanEvery); ; {
		select {
		case <-ctx.Done():
			return nil
		case <-vite.done:
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("the web server stopped: %v", vite.err) //nolint:errorlint // the error can be nil, which %w prints badly
		case <-api.ended():
			api.reportEnd()
		case <-ticks:
			current := scan(".")
			settled := current.same(seen)
			seen = current
			if settled && !current.same(built) {
				built = current
				api.rebuild(ctx, now)
			}
		}
	}
}

// closeAtSecondSignal does not count signals right after the first one: a program
// that started this one may pass on a Ctrl+C that the terminal has also sent here.
func closeAtSecondSignal(now chan<- struct{}) {
	time.Sleep(500 * time.Millisecond)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals
	close(now)
}

// announce prints the address once the web server answers.
func announce(ctx context.Context, out *console, port int) {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for ctx.Err() == nil {
		if conn, err := net.Dial("tcp", address); err == nil {
			conn.Close()
			fmt.Fprintf(out, "\n  %s\n\n", paint(out, bold, "open http://"+address))
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// webPort reads WEB_PORT as web/vite.config.ts does.
func webPort(getenv func(string) string) (int, error) {
	v := getenv("WEB_PORT")
	if v == "" {
		return 5173, nil
	}
	port, err := strconv.Atoi(v)
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("WEB_PORT must be a number from 1 to 65535")
	}
	return port, nil
}

func portFree(setting string, port int) error {
	err := tryPort(port)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("port %d is taken: stop the program that uses it, or change %s in .env", port, setting)
	}
	return err
}

func tryPort(port int) error {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return l.Close()
}

// apiServer builds the app and runs it.
type apiServer struct {
	out   io.Writer
	bin   string // folder for the builds
	grace time.Duration
	// database is where edited migrations are looked for; none if empty.
	database string

	builds  int
	binary  string   // the build that runs
	process *process // nil if none runs
}

// rebuild replaces the running app if it can be built and migrated, and leaves it
// alone otherwise.
func (a *apiServer) rebuild(ctx context.Context, now <-chan struct{}) {
	begin := time.Now()
	a.builds++
	binary := filepath.Join(a.bin, "app"+strconv.Itoa(a.builds))
	files, _ := readMigrations(os.DirFS("db/migrations"))
	// Without the state of git, a commit is no change of the app.
	_, err := output(ctx, "", "go", "build", "-buildvcs=false", "-o", binary, "./cmd/app")
	if now, _ := readMigrations(os.DirFS("db/migrations")); err == nil && !reflect.DeepEqual(now, files) {
		// Nobody knows which of the two would be applied. The next look at the files
		// builds again.
		os.Remove(binary)
		return
	}
	if err == nil {
		if a.process != nil && sameContent(binary, a.binary) {
			os.Remove(binary) // only tests changed, or queries without null gen
			return
		}
		var applied []byte
		if applied, err = output(ctx, "", binary, "migrate"); string(applied) != "nothing to apply\n" {
			_, _ = a.out.Write(applied)
		}
		if a.database != "" {
			warnEdited(ctx, a.out, a.database, files, true)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		state := "nothing runs until the next change"
		if a.process != nil {
			state = "the old version keeps running"
		}
		fmt.Fprintf(a.out, "%v\n%s\n", err, paint(a.console(), red, "failed, "+state))
		os.Remove(binary)
		return
	}

	a.stop(now)
	a.process, err = start(a.out, binary, "serve")
	if err != nil {
		fmt.Fprintln(a.out, err)
		return
	}
	a.binary = binary
	fmt.Fprintf(a.out, "%s in %.1f s\n", paint(a.console(), green, "built"), time.Since(begin).Seconds())
}

// console is what the output goes to in the end, for its colours.
func (a *apiServer) console() io.Writer {
	if l, ok := a.out.(*labelled); ok {
		return l.console
	}
	return a.out
}

// flush shows the last line of an app that has ended, if that line has no end.
func (a *apiServer) flush() {
	if l, ok := a.out.(*labelled); ok {
		l.flush()
	}
}

func (a *apiServer) stop(now <-chan struct{}) {
	if a.process == nil {
		return
	}
	a.process.stop(a.grace, now)
	a.flush()
	os.Remove(a.binary)
	a.process = nil
}

// ended returns a channel that is closed when the app ends by itself.
func (a *apiServer) ended() <-chan struct{} {
	if a.process == nil {
		return nil
	}
	return a.process.done
}

func (a *apiServer) reportEnd() {
	a.flush()
	fmt.Fprintf(a.out, "%s\n", paint(a.console(), red, fmt.Sprintf("the app stopped (%v), and starts again at the next change", a.process.err)))
	a.stop(nil)
}

func sameContent(a, b string) bool {
	first, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	second, err := os.ReadFile(b)
	return err == nil && bytes.Equal(first, second)
}
