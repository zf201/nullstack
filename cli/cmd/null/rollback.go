package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/remote"
)

func rollbackCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		return refuse(stderr, "rollback", args[0])
	}
	return onServer("rollback", stdout, stderr, true, (*serverCommand).rollback)
}

func (c *serverCommand) rollback() error {
	s, err := c.session()
	if err != nil {
		return err
	}
	defer s.close()
	done := during(c.out, "asking the server")
	before, err := s.state(c.ctx)
	done()
	if err != nil {
		return err
	}
	switch {
	case before.Live == "":
		return errors.New("no version is live, so there is nothing to go back from: null deploy")
	case before.Previous == "":
		return fmt.Errorf("the server knows no version before %s: it is the first one, or the one that a rollback has brought back.\nTo get another one, check out its commit and deploy that", before.Live)
	}
	target := before.Previous
	fmt.Fprintf(c.out, "%s\n\n", paint(c.out, bold, "Go back to the version before, on "+s.target.Address))
	fmt.Fprintf(c.out, "%-12s%s\n%-12s%s\n", "from", s.describe(before.Live), "to", s.describe(target))
	if err := s.showWhatStays(before.Live, target); err != nil {
		return err
	}
	if err := s.confirm("go back on " + s.host()); err != nil {
		return err
	}

	fail := func(err error, todo string) error {
		if c.ctx.Err() != nil {
			fmt.Fprintln(c.out)
			s.warn("If the rollback had begun, the server finishes it. null status shows what is live.")
			return err
		}
		return fmt.Errorf("%w\n\n%s\nThe database was not changed.\n%s", err, s.liveNow(err, before.Live), todo)
	}
	if err := s.login(); err != nil {
		return fail(err, "Try again: null rollback")
	}
	// The server goes back to what is the previous version at that moment.
	now, err := s.state(c.ctx)
	if err == nil && (now.Live != before.Live || now.Previous != target) {
		err = fmt.Errorf("somebody else has deployed in the meantime: %s is live now, and before it was %s", orNothing(now.Live), orNothing(now.Previous))
	}
	if err != nil {
		return fail(err, "Look at null status, and then decide again")
	}
	isBack := func() (bool, error) {
		st, err := s.settled()
		return st.Works(target), err
	}
	if _, err := s.step("Go back", nil, "rollback", nil, isBack, func(string) string { return "tried on the server, and then switched" }); err != nil {
		return fail(err, lastWords+" Often the way out is a new version: correct the code, commit, and null deploy")
	}
	if err := s.addressShows(target, false); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "\n%s\nTo go forward again, deploy a commit as always.\n", paint(c.out, bold, "Live: "+target))
	return nil
}

// showWhatStays says what a rollback does not take back.
func (s *session) showWhatStays(live, target string) error {
	from, knownFrom := s.repo.Of(s.ctx, live)
	to, knownTo := s.repo.Of(s.ctx, target)
	if !knownFrom || !knownTo {
		s.warn("This computer does not have both commits, so null cannot say which migrations stay.\nYou may need: git fetch")
		fmt.Fprintf(s.out, "%-12s%s\n", "database", "stays as it is, with all its migrations")
		return nil
	}
	gone, err := s.repo.Between(s.ctx, to, from)
	if err != nil {
		return err
	}
	if len(gone) > 0 {
		fmt.Fprintf(s.out, "%-12s%d %s\n", "goes away", len(gone), plural(len(gone), "commit", "commits"))
	}
	after, err := s.repo.Migrations(s.ctx, from)
	if err != nil {
		return err
	}
	had, err := s.repo.Migrations(s.ctx, to)
	if err != nil {
		return err
	}
	stay := deploy.Without(after, had)
	if len(stay) == 0 {
		fmt.Fprintf(s.out, "%-12s%s\n", "database", "stays as it is; both versions have the same migrations")
		return nil
	}
	fmt.Fprintf(s.out, "%-12s%s\n%-12s%s\n", "database", "stays as it is. These migrations of the newer version stay:", "", strings.Join(few(stay, 15), "\n"+strings.Repeat(" ", 12)))
	for _, name := range stay {
		reasons, err := s.repo.Safe(s.ctx, from, name)
		if err != nil {
			return err
		}
		if len(reasons) > 0 {
			s.warn(name + " was marked as safe only for the version that it replaced: " + strings.Join(reasons, "; ") + ".\nCheck that " + target + " works with it.")
		}
	}
	return nil
}

// restartProblem says what a failed restart means for visitors.
func restartProblem(err error) error {
	failed, ok := errors.AsType[*remote.Failed](err)
	switch {
	case !ok:
		return err
	case isBusy(err):
		return errors.New("another deploy is running, so the app was not restarted. When it is done: null restart")
	case nothingRuns(err):
		return fmt.Errorf("the app does not work with its settings, and nothing runs now. The server goes on trying to start it. It says:\n%w\n\nTo change a setting: null env set <NAME>, and then null restart", err)
	case failed.Code == 2:
		return fmt.Errorf("the server did not restart the app. What runs goes on. It says:\n%w", err)
	}
	return fmt.Errorf("the app does not work with its settings, so the one that runs goes on with the old ones. The server says:\n%w\n\nTo change a setting: null env set <NAME>", err)
}

func restartCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		return refuse(stderr, "restart", args[0])
	}
	return onServer("restart", stdout, stderr, true, (*serverCommand).restart)
}

// restart uses the normal access of the person, as null env does: whoever may change a
// setting there may also restart the app, and it needs no passphrase of null.
func (c *serverCommand) restart() error {
	s, err := c.session()
	if err != nil {
		return err
	}
	defer s.close()
	account, end, err := c.account()
	if err != nil {
		return err
	}
	defer end()
	_, live, err := account.List(c.ctx)
	if err != nil {
		return err
	}
	if live == "" {
		return errors.New("no version is live yet, so there is nothing to restart: null deploy")
	}
	fmt.Fprintf(c.out, "%s\n\n%s\n", paint(c.out, bold, "Restart "+c.name+" on "+s.target.Address), "Live is "+s.describe(live)+".\nIt is first tried with its settings, so visitors do not notice.")
	if err := s.confirm("restart it"); err != nil {
		return err
	}
	fmt.Fprintln(c.out)
	begin := time.Now()
	err = s.patient(func() error {
		defer during(c.out, "restarting the app")()
		return account.Restart(c.ctx)
	})
	if err != nil {
		if c.ctx.Err() != nil {
			s.warn("If the restart had begun, the server finishes it. null status shows how the app is.")
			return err
		}
		if isLost(err) {
			return fmt.Errorf("%w\n\nThe server finishes a restart alone. null status shows how the app is, and null restart can be repeated", err)
		}
		return restartProblem(err)
	}
	finished(c.out, "Restart", live, begin).write(c.out)
	return s.addressShows(live, false)
}
