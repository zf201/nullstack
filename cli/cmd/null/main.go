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
	"strings"
	"syscall"

	"github.com/zf201/nullstack/cli/internal/project"
)

// own are the commands that null handles itself, also outside a project. Every
// other command belongs to the project.
var own = map[string]func(args []string, stdout, stderr io.Writer) int{
	"new":       makeProject,
	"version":   versionCommand,
	"--version": versionCommand,
	"update":    updateCommand,
}

// afterBuild lets a test act between the build and the command taking over.
var afterBuild = func() {}

const help = `null runs the commands of a nullstack project, from any folder inside it.

  null          list the project's commands
  null check    run one of them, this one runs every check
  null new shop make a new project in the folder shop
  null update   install the newest release of null ("null version" says which)

There is no project here: a project has a go.mod and a cmd/dev folder.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one call of null and returns the exit code. It does not return if
// the call is one of the project's commands, which null becomes.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && own[args[0]] != nil {
		return own[args[0]](args[1:], stdout, stderr)
	}
	code, err := become(args)
	switch {
	case errors.Is(err, project.ErrOutside):
		if len(args) == 0 || len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
			fmt.Fprint(stdout, help)
			return 0
		}
		fmt.Fprintf(stderr, "%v, see: null help\n", err)
		return 2
	case err != nil:
		// Go has already said why a build failed, unless something killed it.
		if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) || !exit.Exited() {
			fmt.Fprintln(stderr, err)
		}
		return 1
	}
	return code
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
