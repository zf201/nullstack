package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/zf201/nullstack/cli/internal/scaffold"
)

const newHelp = `usage: null new <name> [--module <path>] [--from <folder>]

Makes a project in the folder <name>: a copy of the template, with its own names,
database and ports, a git repository and a first commit.

  --module   the path of its Go code, such as github.com/you/shop; otherwise <name>
  --from     the template folder of a copy of nullstack; otherwise the template of
             this version of null is downloaded

  null new shop --module github.com/you/shop
`

// makeProject is null new.
func makeProject(args []string, stdout, stderr io.Writer) int {
	o, from, err := newOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, newHelp)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "%v\n\n%s", err, newHelp)
		return 2
	}

	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // as nohup does
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()

	notes, err := create(ctx, &o, from)
	switch {
	case err != nil && ctx.Err() != nil:
		fmt.Fprintln(stderr, "stopped, nothing was made")
		return 130 // as a shell reports Ctrl+C
	case err != nil:
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "Made %s from nullstack %s.\n", o.Name, o.Version)
	for _, note := range notes {
		fmt.Fprintln(stdout, note)
	}
	fmt.Fprintf(stdout, "Next, with Docker running for the database:\n  cd %s && npm ci --prefix web\n  null dev\n", o.Name)
	return 0
}

// newOptions takes the name before, between or after the flags.
func newOptions(args []string) (o scaffold.Options, from string, err error) {
	flags := flag.NewFlagSet("null new", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the caller prints the error and the help
	flags.StringVar(&o.Module, "module", "", "")
	flags.StringVar(&from, "from", "", "")
	var names []string
	for {
		if err := flags.Parse(args); err != nil {
			return o, "", err
		}
		if flags.NArg() == 0 {
			break
		}
		names, args = append(names, flags.Arg(0)), flags.Args()[1:]
	}
	if len(names) != 1 {
		return o, "", fmt.Errorf("null new takes one name, not %d", len(names))
	}
	o.Name = names[0]
	return o, from, nil
}

// create checks what was asked for before it gets the template.
func create(ctx context.Context, o *scaffold.Options, from string) (notes []string, err error) {
	if err := o.Check(); err != nil {
		return nil, err
	}
	var src fs.FS
	if from != "" {
		src, o.Version, err = scaffold.FromFolder(ctx, from)
	} else {
		var download string
		if download, err = os.MkdirTemp("", "null-new-"); err != nil {
			return nil, err
		}
		defer os.RemoveAll(download)
		o.Version = installedVersion()
		src, err = scaffold.FromGitHub(ctx, o.Version, download)
	}
	if err != nil {
		return nil, err
	}
	return scaffold.Create(ctx, src, *o)
}

// installedVersion is the released version that go install has built, or
// something else for a local build.
func installedVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return info.Main.Version
}
