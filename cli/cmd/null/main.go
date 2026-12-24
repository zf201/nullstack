// Command null runs the commands of the nullstack project it is called in:
// "null check" builds the project's cmd/dev and runs it with "check". So each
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
var own = map[string]func(args []string, stdout, stderr io.Writer) int{}

const help = `null runs the commands of a nullstack project, from any folder inside it.

  null          list the project's commands
  null check    run one of them, this one runs every check

There is no project here: a project has a go.mod and a cmd/dev folder.
`

func main() {
	if os.Getenv(witnessVariable) != "" {
		witness()
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one call of null and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && own[args[0]] != nil {
		return own[args[0]](args[1:], stdout, stderr)
	}
	code, err := forward(args)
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

// forward runs args as a command of the project around the current folder.
func forward(args []string) (code int, err error) {
	wd, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	root, err := project.Find(wd)
	if err != nil {
		return 0, err
	}

	// From now on a signal stops null only through what it runs.
	signals := make(chan os.Signal, 8)
	for _, s := range stopSignals {
		if !signal.Ignored(s) { // as nohup does with SIGHUP
			signal.Notify(signals, s)
		}
	}
	defer signal.Stop(signals)

	binary, stopped, err := build(root, signals)
	if stopped != nil {
		return signalled(stopped.(syscall.Signal)), nil
	}
	if err != nil {
		return 0, err
	}
	return execute(binary, folder(wd, root), args, signals)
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

// signalled is the exit code of what a signal ended, as a shell reports it.
func signalled(s syscall.Signal) int { return 128 + int(s) }
