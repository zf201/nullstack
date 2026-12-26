package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/setup"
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
	if why := needsSetup(before.Scripts, before.WebServerDiffers); why != "" {
		return errors.New("nothing was changed. " + sentence(why) + ".\nThen null rollback")
	}
	target := before.Previous
	fmt.Fprintf(c.out, "%s\n\n", paint(c.out, bold, "Go back to the version before, on "+s.target.Address))
	fmt.Fprintf(c.out, "%-12s%s\n%-12s%s\n", "from", s.describe(before.Live), "to", s.describe(target))
	if err := s.showWhatStays(before.Live, target); err != nil {
		return err
	}
	s.warnIfStopped(before)
	if err := s.confirm("go back on " + s.host()); err != nil {
		return err
	}

	fail := func(err error, todo string) error {
		if c.ctx.Err() != nil {
			fmt.Fprintln(c.out)
			s.warn("If the rollback had begun, the server finishes it. null status shows what is live.")
			return err
		}
		switch {
		case isChanged(err):
			todo = "Talk to them, and look at null status. Then decide again"
		case s.unanswered:
			todo = "The server may still be working on it. Look at null status, and then null rollback again, if it is still needed"
		case isBusy(err):
			todo = "Wait until null status shows only one version, and then decide again"
		case !isRefusedOrFailed(err):
			todo = "The rollback was not done. When the reason is solved: null rollback"
		case failedWith(err, 2, "null setup changes both"):
			todo = "Run null setup, and then null rollback"
		case failedWith(err, 2, "this key may"):
			todo = "The scripts on the server are older than this null: null setup brings them up to date"
		}
		return fmt.Errorf("%w\n\n%s\nA rollback does not change the database.\n%s", err, s.liveNow(err, before.Live), todo)
	}
	// The server goes back to what is the previous version at that moment. A repeated
	// rollback finds the target live already.
	s.agreed = func() error {
		now, err := s.state(c.ctx)
		if err == nil {
			err = stoppedSince(before, now)
		}
		if err == nil && now.Live != target && (now.Live != before.Live || now.Previous != target) {
			err = &changed{fmt.Sprintf("somebody else has deployed in the meantime: %s is live now, and before it was %s.\nYou have agreed to go back from %s to %s", orNothing(now.Live), orNothing(now.Previous), before.Live, target)}
		}
		return err
	}
	if err := s.login(); err != nil {
		return fail(err, "Try again: null rollback")
	}
	isBack := func() (bool, error) {
		st, err := s.settled()
		return st.Works(target), err
	}
	out, err := s.step("Go back", nil, "rollback "+before.Live+" "+orRunning(before.Stopped), nil, isBack, func(string) string { return "tried on the server, and then switched" })
	// Without an answer, isBack has looked.
	if said := deploy.Lines(out); err == nil && len(said) > 0 && said[len(said)-1] != "live: "+target {
		err = &changed{fmt.Sprintf("the server has gone back to another version than %s. It says: %s", target, said[len(said)-1])}
	}
	if err != nil {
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
	var shown []string
	for _, name := range few(stay, 15) {
		shown = append(shown, visible(name))
	}
	fmt.Fprintf(s.out, "%-12s%s\n%-12s%s\n", "database", "stays as it is. These migrations of the newer version stay:", "", strings.Join(shown, "\n"+strings.Repeat(" ", 12)))
	for _, name := range stay {
		reasons, err := s.repo.Safe(s.ctx, from, name)
		if err != nil {
			return err
		}
		if len(reasons) > 0 {
			s.warn(visible(name) + " was marked as safe only for the version that it replaced: " + strings.Join(reasons, "; ") + ".\nCheck that " + target + " works with it.")
		}
	}
	return nil
}

// restartProblem says what a failed restart means for visitors, as far as the server has said
// it. A restart never makes another version live.
func restartProblem(err error) error {
	failed, ok := errors.AsType[*remote.Failed](err)
	const correct = "To correct a setting: null env set <NAME>, and then null restart"
	switch {
	case !ok:
		return err
	case isBusy(err):
		return errors.New("another deploy is running, so the app was not restarted. When it is done: null restart")
	case failedWith(err, 3, staysStopped):
		return fmt.Errorf("the app does not start, so it stays stopped. The server says:\n%w\n\n%s", err, correct)
	case nothingRuns(err):
		return fmt.Errorf("the app does not start, and nothing runs now. The server says:\n%w\n\n"+
			"Visitors get no app until this is corrected. The same version stays live, and the server goes on trying to start it.\n%s", err, correct)
	case failed.Code == 2:
		return fmt.Errorf("the server did not restart the app. What runs goes on. It says:\n%w", err)
	case failedWith(err, 1, "does not work, so it does not go live") && !failedWith(err, 1, "No space left on device"):
		return fmt.Errorf("the app does not work with its settings, so it was not restarted. What runs goes on. The server says:\n%w\n\n%s", err, correct)
	case failedWith(err, 1, "did not get ready beside the one that runs"):
		return fmt.Errorf("the restart did not work. What runs goes on. The server says:\n%w\n\nWhen the reason is solved: null restart", err)
	}
	return fmt.Errorf("the restart did not work. The server says:\n%w\n\nnull status shows whether the app runs. When the reason is solved: null restart", err)
}

// restarted returns the version that a restart has started. It is that of a colleague, if they
// have deployed since null looked.
func (c *serverCommand) restarted(a *setup.Account, live string) string {
	_, now, err := a.List(c.ctx)
	if err != nil || now == "" || now == live {
		return live
	}
	finding{mark: warn, text: "Somebody else has deployed in the meantime: " + now + " is live now, and not " + live + ". That one was restarted"}.brief(c.out)
	return now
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
	now, err := account.Standing(c.ctx)
	if err != nil {
		return err
	}
	live := now.Live
	if live == "" {
		return errors.New("no version is live yet, so there is nothing to restart: null deploy")
	}
	if why := needsSetup(now.Scripts, now.WebDiffers); why != "" {
		return errors.New("the app was not restarted. " + sentence(why) + ".\nIt also restarts the app, if that is needed")
	}
	title, how, question, doing, name := "Restart ", "It is first tried with its settings, so visitors do not notice.", "Restart it now?", "restarting the app", "Restart"
	if now.Stopped {
		title, how = "Start ", "A person has stopped it. From now on visitors get it again, and the jobs that waited run."
		question, doing, name = "Start it now?", "starting the app", "Start"
	}
	fmt.Fprintf(c.out, "%s\n\n%s\n", paint(c.out, bold, title+c.name+" on "+s.target.Address), "Live is "+s.describe(live)+".\n"+how)
	// Only a yes, as after null env set: a restart takes nothing away.
	fmt.Fprintln(c.out)
	agreed, err := c.terminal.Yes(c.ctx, question)
	if err != nil {
		return err
	}
	if !agreed {
		return errStopped
	}
	fmt.Fprintln(c.out)
	begin := time.Now()
	err = s.patient(func() func() { return during(c.out, doing) }, func() error { return account.Restart(c.ctx) })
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
	live = c.restarted(account, live)
	finished(c.out, name, live, begin).write(c.out)
	return s.addressShows(live, false)
}
