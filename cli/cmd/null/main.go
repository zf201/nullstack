// Command null runs the commands of the nullstack project it is called in:
// "null check" builds the project's cmd/dev and becomes it, with "check". So each
// project keeps the version of the commands it was made with.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/selfupdate"
)

// command is one that null handles itself, also outside a project. Every other
// command belongs to the project.
type command struct {
	group   string
	name    string
	summary string
	flags   []string
	takes   string
	help    string
	run     func(args []string, stdout, stderr io.Writer) int
}

var own = []command{
	{group: "Start", name: "new", summary: "make a project in the folder <name>", flags: []string{"--module", "--from", "--no-install"}, takes: "<name>", run: makeProject, help: `
A copy of the template, with its own names, database and ports, a git repository
with a first commit, and the packages of the web app.

  --module <path>   the path of its Go code, such as github.com/you/shop;
                    otherwise <name>
  --from <folder>   the template folder of a copy of nullstack; otherwise the
                    template of this version of null is downloaded
  --no-install      do not install the packages of the web app

  null new shop --module github.com/you/shop`},
	{group: "This computer", name: "update", summary: "install the newest release of null", flags: []string{"--check"}, run: updateCommand, help: `
Uses go install, so Go verifies the download. It never changes a project.

  --check   only say whether there is a newer release

  null update --check`},
	{group: "This computer", name: "version", summary: "print the version of null", run: versionCommand, help: `
null --version does the same.

  null version`},
}

// afterBuild lets a test act between the build and the command taking over.
var afterBuild = func() {}

func main() {
	os.Exit(run(os.Args[1:], newConsole(os.Stdout, nil), newConsole(os.Stderr, nil)))
}

func isHelp(arg string) bool { return arg == "--help" || arg == "-h" }

// run executes one call of null and returns the exit code. It does not return if
// the call is one of the project's commands, which null becomes.
func run(args []string, stdout, stderr io.Writer) int {
	asked := args // without the word help
	wantsHelp := slices.ContainsFunc(args, isHelp)
	if len(args) == 2 && args[0] == "help" {
		asked, wantsHelp = args[1:], true
	}
	if len(asked) > 0 {
		name := asked[0]
		if name == "--version" {
			name = "version"
		}
		if i := slices.IndexFunc(own, func(c command) bool { return c.name == name }); i >= 0 {
			if wantsHelp {
				writeHelp(stdout, strings.TrimSpace("null "+name+" "+own[i].takes), own[i].summary, own[i].help)
				return 0
			}
			return own[i].run(args[1:], stdout, stderr)
		}
	}
	code, err := become(args)
	switch {
	case errors.Is(err, project.ErrOutside):
		if len(args) == 0 || len(args) == 1 && (args[0] == "help" || isHelp(args[0])) {
			outside(stdout)
			return 0
		}
		var names []string
		for _, c := range own {
			names = append(names, c.name)
		}
		complain(stderr, fmt.Sprintf("%v, %s", err, suggestion(asked[0], names)))
		return 2
	case err != nil:
		// Go has already said why a build failed, unless something killed it.
		if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) || !exit.Exited() {
			complain(stderr, err.Error())
		}
		return 1
	}
	return code
}

// outside is the help where there is no project.
func outside(w io.Writer) {
	version := strings.TrimPrefix(selfupdate.Current(), "v")
	if version == "dev" {
		version = "(local build)"
	}
	fmt.Fprintf(w, "%s   makes and runs nullstack projects\n\n", paint(w, bold, "null "+version))
	var entries []entry
	for _, c := range own {
		entries = append(entries, entry{c.group, strings.TrimSpace(c.name + " " + c.takes), c.summary})
	}
	overview(w, entries)
	fmt.Fprintf(w, "\nYou are not in a project. To make one: %s\n", paint(w, cyan, "null new shop"))
}

// refuse says which argument a command does not take.
func refuse(stderr io.Writer, name, arg string) int {
	complain(stderr, fmt.Sprintf("null %s does not take %q, see: null %s --help", name, arg, name))
	return 2
}

// become replaces this process with the command args of the project around the
// current folder. Input, output, terminal, signals and the exit code are then
// those of the command. It only returns if that did not happen.
func become(args []string) (code int, err error) {
	wd, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	root, err := project.Find(wd)
	if err != nil {
		return 0, err
	}

	binary, stopped, err := buildUnlessStopped(root)
	switch {
	case stopped != nil:
		return 128 + int(stopped.(syscall.Signal)), nil // as a shell reports it
	case err != nil:
		return 0, err
	}

	dir := folder(wd, root)
	if err := errors.Join(os.Chdir(dir), os.Setenv("PWD", dir)); err != nil {
		return 0, err
	}
	return 0, syscall.Exec(binary, append([]string{binary}, args...), os.Environ())
}

// buildUnlessStopped builds, and returns the signal that asked null to stop
// meanwhile. Afterwards signals act as they did before: those caught here by
// ending the process, those that were ignored not at all.
func buildUnlessStopped(root string) (binary string, stopped os.Signal, err error) {
	signals := make(chan os.Signal, 1)
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(s) { // as nohup does with SIGHUP
			signal.Notify(signals, s)
		}
	}
	binary, stopped, err = build(root, signals)
	afterBuild()
	// When Stop returns, a signal is either in the channel or has its usual
	// effect, so none gets lost before the command takes over.
	signal.Stop(signals)
	if stopped == nil {
		select {
		case stopped = <-signals:
		default:
		}
	}
	return binary, stopped, err
}

// folder is the current folder, by the name under which it is inside root:
// cmd/dev looks for the project from the name alone, without following links.
func folder(wd, root string) string {
	real, err := filepath.EvalSymlinks(wd)
	if err == nil && (real == root || strings.HasPrefix(real, strings.TrimSuffix(root, "/")+"/")) {
		return real
	}
	return wd
}
