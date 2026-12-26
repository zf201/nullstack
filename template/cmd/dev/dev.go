package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

// dev checks all it can before it starts anything. Then it looks at the files again and
// again, which needs no library to be told of changes, and rebuilds the API. Vite does
// the same for the web app by itself.
func dev(ctx context.Context, t *tool, args []string) error {
	getenv, err := environment(t.out)
	if err != nil {
		return err
	}
	cfg, local, err := localDatabase(t.out)
	if err != nil {
		return err
	}
	web, err := webPort(getenv)
	if err != nil {
		return err
	}
	if err := alreadyRuns(ctx, cfg.Port, web); err != nil {
		return err
	}
	if err := errors.Join(nodeModules(), sameWebPort(getenv, web), portFree("PORT", cfg.Port), portFree("WEB_PORT and BASE_URL", web)); err != nil {
		return err
	}
	unlock, free := lockProject(syscall.LOCK_SH)
	if !free {
		return errors.New("null db reset is running in this project, start null dev when it has ended")
	}
	defer unlock()
	out, ok := t.out.(*console)
	if !ok {
		out = &console{w: t.out}
	}
	fmt.Fprintf(out, "%s %s\n\n", paint(out, bold, pageTitle()), paint(out, faint, "· "+cfg.Env))
	begin := time.Now()
	if err := startDatabase(ctx, out, cfg.DatabaseURL); err != nil {
		return err
	}
	finished(out, "Database", local.Name+" on "+local.Host+":"+local.Port, begin).write(out)
	bin, err := os.MkdirTemp("", "dev-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(bin)

	pretty := out.person && !slices.Contains(args, "--raw")
	apiOut, webOut := out.labelled("api", pretty), out.labelled("web", pretty)
	now := make(chan struct{}) // closed by a second Ctrl+C

	api := &apiServer{out: apiOut, bin: bin, grace: stopGrace}
	if cfg.Env != "production" {
		api.database = cfg.DatabaseURL
	}
	if cfg.Env == "development" {
		if api.samples, err = isNew(ctx, cfg.DatabaseURL); err != nil {
			return err
		}
	}
	defer func() {
		if api.samples && isFile(seedFile) {
			finding{warn, "Sample data", "not added, because null dev stopped before", "null db seed"}.write(out)
		}
	}()
	built := scan(".")
	api.rebuild(ctx, now)
	defer api.stop(now)
	begin = time.Now()
	vite, err := startIn("web", webOut, "node_modules/.bin/vite", "--clearScreen", "false")
	if err != nil {
		return err
	}
	defer func() { // before the API, which may still finish some work
		vite.stop(5*time.Second, now)
		webOut.flush()
	}()
	go func() {
		if !answers(ctx, web) {
			return
		}
		finished(out, "Web", "ready", begin).write(out)
		mail := "is printed here, also the codes to sign in"
		switch {
		case !settings.UsesSMTP && cfg.MailKey != "":
			mail = "goes to the mail service of MAIL_API_KEY"
		case settings.UsesSMTP && cfg.SMTPURL != "":
			mail = "goes to the server of SMTP_URL"
		}
		fmt.Fprintf(out, "\n%s %s\n", paint(out, green, "➜ Open"), paint(out, bold+cyan, fmt.Sprintf("  http://127.0.0.1:%d", web)))
		fmt.Fprintf(out, "  API    http://127.0.0.1:%d\n  Mail   %s\n  Stop   Ctrl+C; the database keeps running\n\n", cfg.Port, mail)
	}()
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

// answers waits until a program listens on the port.
func answers(ctx context.Context, port int) bool {
	for ctx.Err() == nil {
		if conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			conn.Close()
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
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

// sameWebPort guards against a WEB_PORT that was changed without BASE_URL, which has
// it too: links in mails would open the app of another project.
func sameWebPort(getenv func(string) string, web int) error {
	base, err := url.Parse(getenv("BASE_URL"))
	if err != nil || base.Hostname() != "127.0.0.1" && base.Hostname() != "localhost" || base.Port() == strconv.Itoa(web) {
		return nil
	}
	return fmt.Errorf("BASE_URL has port %s, but WEB_PORT is %d; links in mails would not open this app", cmp.Or(base.Port(), "80"), web)
}

// builtApp is the name that null dev gives to a build of the app.
var builtApp = regexp.MustCompile(`^app\d+, `)

// alreadyRuns names the programs of this project that have its ports: null dev in
// another terminal, or what it left behind when it was killed.
func alreadyRuns(ctx context.Context, ports ...int) error {
	var names, processes []string
	var runs portUser
	certain := false
	for _, port := range ports {
		if !errors.Is(tryPort(port), syscall.EADDRINUSE) {
			continue
		}
		user := findPortUser(ctx, strconv.Itoa(port))
		if !user.ours {
			continue
		}
		names = append(names, user.name)
		if !slices.Contains(processes, user.process) {
			processes = append(processes, user.process)
		}
		runs.dev = runs.dev || user.dev
		certain = certain || user.dev || builtApp.MatchString(user.name)
	}
	if len(names) == 0 {
		return nil
	}
	runs.process = strings.Join(processes, " ")
	who, them := "this project already runs", "it"
	switch {
	case certain:
	case len(names) == 1:
		who = "a program in this project's folder has the port"
	default:
		who, them = "programs in this project's folder have its ports", "them"
	}
	return fmt.Errorf("%s: %s\nTo stop %s: %s", who, strings.Join(names, ", and "), them, runs.stop())
}

// portFree is tryPort with an error that says what to do.
func portFree(setting string, port int) error {
	err := tryPort(port)
	if errors.Is(err, syscall.EADDRINUSE) {
		return fmt.Errorf("port %d is taken\nStop the program that uses it, or change %s in .env.", port, setting) //nolint:revive,staticcheck // two sentences for people
	}
	return err
}

// tryPort listens for a moment, which is the only sure way to know.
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
	// database is where changed migrations are looked for; none if empty.
	database string
	warned   []finding // what was said of them last
	samples  bool      // the database is new, and gets the sample data after its migrations

	builds  int
	binary  string   // the build that runs
	process *process // nil if none runs
	broken  bool     // the last build failed
}

// rebuild replaces the running app if it can be built and migrated, and leaves it
// alone otherwise.
func (a *apiServer) rebuild(ctx context.Context, now <-chan struct{}) {
	begin := time.Now()
	a.builds++
	binary := filepath.Join(a.bin, "app"+strconv.Itoa(a.builds))
	files, _ := readMigrations(os.DirFS("db/migrations"))
	done := during(a.console(), "building the API")
	// Without the state of git, a commit is no change of the app.
	_, err := output(ctx, "", "go", "build", "-buildvcs=false", "-o", binary, "./cmd/app")
	done()
	if after, _ := readMigrations(os.DirFS("db/migrations")); err == nil && !reflect.DeepEqual(after, files) {
		// Nobody knows which of the two would be applied. The next look at the files
		// builds again.
		os.Remove(binary)
		return
	}
	failed := "the build failed"
	if err == nil {
		if a.process != nil && sameContent(binary, a.binary) {
			os.Remove(binary) // only tests changed, or queries without null gen
			if a.broken {
				a.say(fine, "repaired, the version that runs is the right one")
			}
			a.broken = false
			return
		}
		built := time.Now()
		var applied []byte
		if applied, err = output(ctx, "", binary, "migrate"); err != nil {
			failed = "a migration failed"
		} else {
			a.sayApplied(string(applied), built)
		}
		if a.database != "" {
			found := changedFindings(ctx, a.database, files, true)
			if !slices.Equal(found, a.warned) {
				for _, f := range found {
					f.write(a.console())
				}
			}
			a.warned = found
		}
		if err == nil && a.samples {
			a.samples = false
			// The app works without.
			if seedErr := addSamples(ctx, a.console(), a.database); seedErr != nil {
				finding{warn, "Sample data", seedErr.Error(), "correct " + seedFile + ", then run null db seed"}.write(a.console())
			}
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
		a.broken = true
		a.say(problem, failed+", "+state)
		why := err.Error()
		if end := strings.LastIndexByte(why, '\n'); end > 0 {
			why = why[:end] // the last line is only the call that failed
		}
		fmt.Fprintln(a.out, strings.TrimRight(brief("null dev", why), "\n"))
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
	took := fmt.Sprintf("built in %.1f s", time.Since(begin).Seconds())
	switch {
	case a.builds == 1:
		finished(a.console(), "API", "built", begin).write(a.console())
	case a.broken:
		a.say(fine, "repaired, "+took)
	default:
		a.say(fine, took)
	}
	a.broken = false
}

// say marks a line of null dev among those of the app.
func (a *apiServer) say(m mark, text string) {
	style := green
	if m == problem {
		style = bold + red
	}
	text = paint(a.console(), style, string(m)+" "+text)
	if l, ok := a.out.(*labelled); ok {
		l.say(text)
		return
	}
	fmt.Fprintln(a.out, text)
}

// sayApplied counts the migrations at the start, when a new database gets all of them.
// Later it names them, because somebody has just written one.
func (a *apiServer) sayApplied(names string, since time.Time) {
	names = strings.TrimSpace(names)
	if a.builds > 1 {
		if names != "nothing to apply" {
			a.say(fine, "applied "+strings.ReplaceAll(names, "\n", ", "))
		}
		return
	}
	text := names
	if queue := strings.Count(names, "river "); queue > 0 {
		text = fmt.Sprintf("%d of the app, %d of the job queue", strings.Count(names, "\n")+1-queue, queue)
	}
	finished(a.console(), "Migrations", strings.ReplaceAll(text, "\n", ", "), since).write(a.console())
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

// reportEnd is for an app that ended by itself, such as after an error at its start. To
// start the same build again would most likely end the same way.
func (a *apiServer) reportEnd() {
	a.flush()
	a.say(problem, fmt.Sprintf("the app stopped (%v), and starts again at the next change", a.process.err))
	a.stop(nil)
}

// sameContent reports whether two builds are the same, which they are if the code is.
func sameContent(a, b string) bool {
	first, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	second, err := os.ReadFile(b)
	return err == nil && bytes.Equal(first, second)
}
