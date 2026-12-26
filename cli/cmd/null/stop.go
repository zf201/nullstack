package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/server"
	"github.com/zf201/nullstack/cli/internal/setup"
)

// staysStopped is in the words of remote.sh when a version did not start, and a person had
// stopped the app before.
const staysStopped = "stays stopped"

func stopCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		return refuse(stderr, "stop", args[0])
	}
	return onServer("stop", stdout, stderr, true, (*serverCommand).stop)
}

// stop uses the normal access of the person: a key that can stop the app would let whoever
// steals it do so.
func (c *serverCommand) stop() error {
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
	if now.Live == "" {
		return errors.New("no version is live yet, so there is nothing to stop")
	}
	old := now.Scripts != server.Scripts()
	if old && !now.CanStop { // they would start it again
		return errors.New("the app was not stopped. " + sentence(needsSetup(now.Scripts, false)) + ".\nThat is safe while the app runs, and shows first what it changes. Then null stop")
	}
	text := "Visitors then see a short page that it is closed for now, and jobs and mails wait. What it does\n" +
		"just now gets up to 20 seconds to finish. It stays stopped, also after a restart of the server,\nuntil null restart starts it. The database does not change."
	if now.Stopped {
		text = "It is stopped already. This makes sure that nothing of it runs."
	}
	fmt.Fprintf(c.out, "%s\n\nLive is %s.\n%s\n\n", paint(c.out, bold, "Stop "+c.name+" on "+s.target.Address), s.describe(now.Live), text)
	agreed, err := c.terminal.Yes(c.ctx, "Stop it now?")
	if err != nil {
		return err
	}
	if !agreed {
		return errStopped
	}
	fmt.Fprintln(c.out)
	if err := s.halt(account); err != nil {
		return err
	}
	switch sight, why := s.visit(now.Live, 0); sight {
	case deploy.Closed:
		finding{mark: fine, what: "Address", text: s.target.Address + " says that it is closed for now"}.write(c.out)
	default: // such as one that is not connected yet
		finding{mark: warn, what: "Address", text: s.target.Address + " " + why, fix: "look at it in a browser. The app itself is stopped"}.write(c.out)
	}
	if old {
		finding{mark: warn, what: "Server", text: sentence(needsSetup(now.Scripts, false)) + ".\nnull restore needs that first. It leaves the app stopped"}.write(c.out)
	}
	fmt.Fprintf(c.out, "\nTo start it again: %s\n", paint(c.out, cyan, "null restart"))
	return nil
}

// halt stops the app and writes the line of that step.
func (s *session) halt(account *setup.Account) error {
	begin := time.Now()
	err := s.patient(func() func() { return during(s.out, "stopping the app") }, func() error { return account.Stop(s.ctx) })
	switch {
	case s.ctx.Err() != nil:
		s.warn("If the stop had begun, the server finishes it. null status shows how the app is.")
		return err
	case isLost(err):
		return fmt.Errorf("%w\n\nThe server finishes a stop alone. null status shows how the app is, and null stop can be repeated", err)
	case isBusy(err):
		return errors.New("another deploy is running, so the app was not stopped. Try again: null stop")
	case err != nil:
		return fmt.Errorf("the app may still run. The server says:\n%w\n\nnull status shows how it is", err)
	}
	finished(s.out, "Stop", "nothing of it runs, and nothing starts it", begin).write(s.out)
	return nil
}

// warnIfStopped says before a question that the answer also starts an app that somebody has
// stopped, perhaps for a good reason.
func (s *session) warnIfStopped(st deploy.State) {
	if st.Stopped != "" {
		s.warn("A person has stopped the app, since " + sinceWhen(st.Stopped) + ". This starts it again for visitors.")
	}
}

// sinceWhen shows a time of the server as here.
func sinceWhen(text string) string {
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return text
	}
	return at.Local().Format("2006-01-02 15:04") + ", " + ago(time.Since(at)) + " ago"
}
