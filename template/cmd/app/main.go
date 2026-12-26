// Command app is the application's single binary.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// usage has a line for each command of the switch in run. A new command belongs in both.
const usage = `usage: app <command>

commands:
  serve                run the web server and the jobs
  serve --no-jobs      run the web server; jobs are saved but not run
  check                say what would keep serve from starting; changes nothing
  status --json        version, migrations, failed jobs and backups, for programs
  migrate              apply the pending database migrations
  migrate --status     list the pending database migrations
  backup               back up the database now
  backup --keep <dir>  save one in a folder here, and upload it; it stays until you delete it
  backup --deploy <dir>
                       the same before migrations; deletes old ones of deploys there
  backup --status      show the last good backup; fails if it is missing or too old
  backup --test-alarm  send the mail that a failed backup would, as a test
  job run <kind>       run a job now, or list the jobs; only for development
  openapi              print the API as an OpenAPI document
  routes               list the operations of the API and who may call them`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one subcommand and returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	var err error
	switch {
	case slices.Equal(args, []string{"serve"}):
		err = serve(ctx, stdout, true)
	case slices.Equal(args, []string{"serve", "--no-jobs"}):
		err = serve(ctx, stdout, false)
	case slices.Equal(args, []string{"check"}):
		err = checkApp(ctx, stdout)
	case slices.Equal(args, []string{"status", "--json"}):
		err = printStatus(ctx, stdout)
	case slices.Equal(args, []string{"migrate"}):
		err = migrate(ctx, stdout, stderr)
	case slices.Equal(args, []string{"migrate", "--status"}):
		err = migrationStatus(ctx, stdout)
	case slices.Equal(args, []string{"backup"}):
		err = backupNow(ctx, stdout)
	case len(args) == 3 && args[0] == "backup" && (args[1] == "--keep" || args[1] == "--deploy") && args[2] != "" && args[2][0] != '-':
		err = keepBackup(ctx, args[2], args[1] == "--deploy", stdout, stderr)
	case slices.Equal(args, []string{"backup", "--status"}):
		err = backupStatus(ctx, stdout)
	case slices.Equal(args, []string{"backup", "--test-alarm"}):
		err = backupTestAlarm(ctx, stdout)
	case slices.Equal(args, []string{"job", "run"}):
		err = runJob(ctx, "", stdout, stderr)
	case len(args) == 3 && args[0] == "job" && args[1] == "run":
		err = runJob(ctx, args[2], stdout, stderr)
	case slices.Equal(args, []string{"openapi"}):
		err = openAPI(stdout)
	case slices.Equal(args, []string{"routes"}):
		err = routes(stdout)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
