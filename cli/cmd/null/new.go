package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/zf201/nullstack/cli/internal/scaffold"
	"github.com/zf201/nullstack/cli/internal/selfupdate"
)

// makeProject is null new.
func makeProject(args []string, stdout, stderr io.Writer) int {
	o, from, install, err := newOptions(args)
	if err != nil {
		complain(stderr, err.Error()+", see: null new --help")
		return 2
	}

	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // as nohup does
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()

	done := during(stdout, "copying the template")
	made, err := create(ctx, &o, from)
	done()
	switch {
	case err != nil && ctx.Err() != nil:
		complain(stderr, "stopped, nothing was made")
		return 130 // as a shell reports Ctrl+C
	case err != nil:
		complain(stderr, err.Error())
		return 1
	}
	finding{mark: fine, what: "Template", text: "nullstack " + o.Version}.write(stdout)
	module := o.Module
	if module == "" {
		module = o.Name
	}
	finding{mark: fine, what: "Names", text: "app " + made.Title + ", Go module " + module}.write(stdout)
	finding{mark: fine, what: "Database", text: "its own, on port " + made.Port + ", password in .env"}.write(stdout)
	if made.Commit != "" {
		finding{mark: fine, what: "Git", text: "first commit " + made.Commit}.write(stdout)
	}
	for _, note := range made.Git {
		finding{mark: warn, what: "Git", text: note}.write(stdout)
	}
	const installLater = "npm ci --prefix web"
	installed := false
	if install {
		installed = installPackages(ctx, stdout, filepath.Join(o.Name, "web"))
	} else {
		finding{mark: unchecked, what: "Web packages", text: "not installed"}.write(stdout)
	}

	fmt.Fprintf(stdout, "\n%s\n\n  %s\n", paint(stdout, bold, made.Title+" is ready."), paint(stdout, cyan, "cd "+o.Name))
	if !installed {
		fmt.Fprintf(stdout, "  %s\n", paint(stdout, cyan, installLater))
	}
	fmt.Fprintf(stdout, "  %s   start it; Docker has to be running\n", paint(stdout, cyan, "null dev"))
	for i, note := range made.Tools {
		if i == 0 {
			fmt.Fprintln(stdout)
		}
		finding{mark: warn, what: "This computer", text: note}.write(stdout)
	}
	if ctx.Err() != nil {
		return 130
	}
	return 0
}

var addedPackages = regexp.MustCompile(`added (\d+) packages`)

// npmLimit is for a server that says nothing, for which npm waits much longer. A
// test shortens it.
var npmLimit = 5 * time.Minute

// installPackages reports whether it did. The project is complete without, so
// what went wrong only has to be said.
func installPackages(ctx context.Context, w io.Writer, dir string) bool {
	f := finding{mark: unchecked, what: "Web packages"}
	defer func() { f.write(w) }()
	if _, err := exec.LookPath("npm"); err != nil {
		f.text = "not installed, because npm is missing"
		return false
	}
	begin := time.Now()
	done := during(w, "installing the web packages")
	// Its audit is about packages for development, and alarms without a reason. They
	// are needed with NODE_ENV=production too.
	limited, stop := context.WithTimeout(ctx, npmLimit)
	defer stop()
	cmd := exec.CommandContext(limited, "npm", "ci", "--no-audit", "--no-fund", "--include=dev", "--fetch-retries=1",
		"--fetch-retry-mintimeout=1000", "--fetch-retry-maxtimeout=5000")
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	done()
	if err == nil { // a setting such as dry-run makes npm succeed without installing
		_, err = os.Stat(filepath.Join(dir, "node_modules", ".bin"))
	}
	switch {
	case ctx.Err() != nil:
		f.text = "not installed, because you stopped it"
	case err != nil && limited.Err() != nil:
		f.mark, f.text = problem, fmt.Sprintf("not installed, gave up after %s", npmLimit)
	case err != nil:
		said, _, _ := strings.Cut(strings.TrimSpace(out.String()), "\nnpm error     at ") // where npm itself failed
		lines := strings.Split(said, "\n")
		f.mark, f.text = problem, "not installed, npm says:\n"+strings.Join(lines[max(0, len(lines)-10):], "\n")
	default:
		text := "installed"
		if n := addedPackages.FindStringSubmatch(out.String()); n != nil {
			text = n[1] + " installed"
		}
		f = finished(w, "Web packages", text, begin)
		return true
	}
	return false
}

// newOptions takes the name before, between or after the flags.
func newOptions(args []string) (o scaffold.Options, from string, install bool, err error) {
	flags := flag.NewFlagSet("null new", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the caller prints the error
	flags.StringVar(&o.Module, "module", "", "")
	flags.StringVar(&from, "from", "", "")
	later := flags.Bool("no-install", false, "")
	var names []string
	for {
		if err := flags.Parse(args); err != nil {
			return o, "", false, err
		}
		if flags.NArg() == 0 {
			break
		}
		names, args = append(names, flags.Arg(0)), flags.Args()[1:]
	}
	if len(names) != 1 {
		return o, "", false, fmt.Errorf("null new takes one name, not %d", len(names))
	}
	o.Name = names[0]
	return o, from, !*later, nil
}

// create checks what was asked for before it gets the template.
func create(ctx context.Context, o *scaffold.Options, from string) (made scaffold.Made, err error) {
	if err := o.Check(); err != nil {
		return made, err
	}
	var src fs.FS
	if from != "" {
		src, o.Version, err = scaffold.FromFolder(ctx, from)
	} else {
		var download string
		if download, err = os.MkdirTemp("", "null-new-"); err != nil {
			return made, err
		}
		defer os.RemoveAll(download)
		o.Version = selfupdate.Current()
		src, err = scaffold.FromGitHub(ctx, o.Version, download)
	}
	if err != nil {
		return made, err
	}
	return scaffold.Create(ctx, src, *o)
}
