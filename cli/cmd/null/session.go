package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
)

// Times of the talk with the server. A test shortens them.
var (
	busyFor    = 3 * time.Minute // to wait for the deploy of somebody else
	silentFor  = 3 * time.Minute // to wait for a server that does not answer
	addressFor = 15 * time.Second
	pause      = 2 * time.Second
)

// deployIdle is how long the login of the deploy key outlives its last command, if null is
// killed. It is short, because this login may change everything.
const deployIdle = time.Minute

// maxLosses is how often a deploy goes on after the connection broke.
const maxLosses = 3

// session is the talk with the server through the two keys of null.
type session struct {
	*serverCommand
	target remote.Target
	keys   remote.Keys
	repo   deploy.Repo
	reader *remote.Connection // status, logs, pending: without a passphrase
	writer *remote.Connection // nil until the person has logged in
	losses int
}

func (c *serverCommand) session() (*session, error) {
	t, err := remote.LoadTarget(c.root)
	if err != nil {
		return nil, err
	}
	keys, err := remote.KeysFor(c.module, t)
	if err != nil {
		return nil, err
	}
	if !keys.Knows() || keys.Public(server.Read) == "" || keys.Public(server.Deploy) == "" {
		return nil, errors.New("this computer has no keys for the server of this project yet: null setup makes them")
	}
	return &session{serverCommand: c, target: t, keys: keys, repo: deploy.Repo{Root: c.root}, reader: remote.WithKey(t, keys, server.Read)}, nil
}

func (s *session) close() {
	s.reader.Close()
	if s.writer != nil {
		s.writer.Close()
		s.writer = nil
	}
}

// host is the address without https://, as people say it.
func (s *session) host() string {
	u, _ := url.Parse(s.target.Address)
	return u.Host
}

// state asks how the app is.
func (s *session) state(ctx context.Context) (deploy.State, error) {
	// The app itself may need 40 seconds, if its database or its storage do not answer.
	limited, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	out, _, err := s.reader.Ask(limited, nil, "status")
	switch {
	case ctx.Err() != nil:
		return deploy.State{}, ctx.Err()
	case limited.Err() != nil:
		return deploy.State{}, &remote.Lost{Said: "no answer to status within 75 seconds"}
	case err != nil:
		return deploy.State{}, s.keyProblem(err)
	}
	return deploy.ParseState(out)
}

// keyProblem explains why a key of null does not get in.
func (s *session) keyProblem(err error) error {
	lost, ok := errors.AsType[*remote.Lost](err)
	switch {
	case ok && strings.Contains(lost.Said, "Permission denied"):
		return fmt.Errorf("the server does not accept the key of this computer, or the passphrase was wrong.\nIf the passphrase is right, null setup adds the key again: %w", err)
	case ok && strings.Contains(lost.Said, "Host key verification failed"):
		return loginProblem(err, s.target, s.keys)
	}
	return err
}

// login opens the access with the deploy key. ssh itself asks for the passphrase.
func (s *session) login() error {
	if s.writer != nil {
		return nil
	}
	fmt.Fprintln(s.out)
	writer := remote.WithKey(s.target, s.keys, server.Deploy)
	if err := writer.Open(s.ctx, true, deployIdle); err != nil {
		return s.keyProblem(err)
	}
	fmt.Fprintln(s.out)
	s.writer = writer
	return nil
}

func isLost(err error) bool { _, ok := errors.AsType[*remote.Lost](err); return ok }

// isBusy reports whether the server refused a command only because of another deploy.
func isBusy(err error) bool {
	failed, ok := errors.AsType[*remote.Failed](err)
	return ok && strings.Contains(failed.Said, "another deploy is running")
}

// nothingRuns reports whether the server says that visitors get no answer.
func nothingRuns(err error) bool {
	failed, ok := errors.AsType[*remote.Failed](err)
	return ok && failed.Code == 3
}

func (s *session) sleep(d time.Duration) error {
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s *session) warn(text string) { finding{mark: warn, text: text}.brief(s.out) }

// patient repeats a call while the server is busy with another deploy, up to a limit.
func (s *session) patient(call func() error) error {
	for start, said := time.Now(), false; ; {
		err := call()
		if !isBusy(err) || time.Since(start) > busyFor {
			return err
		}
		if !said {
			said = true
			s.warn(fmt.Sprintf("Another deploy is running. Waiting for its end, up to %.0f minutes.", max(busyFor.Minutes(), 1)))
		}
		done := during(s.out, "waiting for the other deploy")
		err = s.sleep(pause)
		done()
		if err != nil {
			return err
		}
	}
}

// order runs a command with the deploy key, until it has an answer: it waits for another
// deploy, and after a lost connection it logs in again and repeats the command, which every
// command allows. If the lost one did its work all the same, isDone may say so. busy starts
// the moving line. It must not move while ssh asks for the passphrase.
func (s *session) order(busy func() (done func()), command string, stdin func() io.Reader, isDone func() (bool, error)) (out, said string, err error) {
	for {
		if err := s.login(); err != nil {
			return "", "", err
		}
		err = s.patient(func() (err error) {
			var input io.Reader
			if stdin != nil {
				input = stdin()
			}
			defer busy()()
			out, said, err = s.writer.Ask(s.ctx, input, command)
			return err
		})
		if !isLost(err) {
			return out, said, err
		}
		s.writer.Close()
		s.writer = nil
		if s.losses++; s.losses > maxLosses {
			return out, said, err
		}
		s.warn("The connection broke. Asking the server what is true now.")
		if waitErr := s.waitForServer(); waitErr != nil {
			return out, said, waitErr
		}
		if isDone != nil {
			if done, doneErr := isDone(); doneErr != nil || done {
				return "", "", doneErr
			}
		}
		s.warn("The server answers again. To go on, it needs your passphrase once more.")
	}
}

// waitForServer waits until the server answers again.
func (s *session) waitForServer() error {
	defer during(s.out, "waiting for the server")()
	for start := time.Now(); ; {
		_, err := s.state(s.ctx)
		if err == nil || !isLost(err) || time.Since(start) > silentFor {
			return err
		}
		if err := s.sleep(pause); err != nil {
			return err
		}
	}
}

// settled waits for the end of a switch that lost its connection: the script on the server
// goes on alone. While it works there is a second process of the app, except in moments, so
// the state must be the same several times in a row.
func (s *session) settled() (st deploy.State, err error) {
	defer during(s.out, "waiting for the server to finish")()
	live := ""
	for same, start := 0, time.Now(); same < 4; {
		if st, err = s.state(s.ctx); err != nil && !isLost(err) {
			return st, err
		}
		switch {
		case err == nil && len(st.AlsoRunning) == 0 && (same == 0 || st.Live == live):
			same++
			live = st.Live
		case time.Since(start) > silentFor:
			if err == nil {
				err = errors.New("the server is still busy with the switch")
			}
			return st, err
		default:
			same = 0
		}
		if err := s.sleep(pause); err != nil {
			return st, err
		}
	}
	return st, nil
}

// confirm asks the person to type the name of the app. Nothing else agrees.
func (s *session) confirm(what string) error {
	fmt.Fprintln(s.out)
	agreed, err := s.terminal.Word(s.ctx, fmt.Sprintf("Type %s to %s", paint(s.out, bold, s.name), what), s.name)
	if err != nil {
		return err
	}
	if !agreed {
		return errStopped
	}
	return nil
}

// visit looks at the public address until it shows the version, for a while.
func (s *session) visit(version string, patience time.Duration) (deploy.Sight, string) {
	for start := time.Now(); ; {
		sight, why := deploy.Visit(s.ctx, visitor, s.target.Address, version)
		if sight == deploy.Elsewhere {
			patience = min(patience, 3*time.Second) // another site does not turn into the app
		}
		if sight == deploy.Shown || time.Since(start) >= patience || s.sleep(500*time.Millisecond) != nil {
			return sight, why
		}
	}
}

// addressShows is the last step: what visitors get. first says that no version was live
// before.
func (s *session) addressShows(version string, first bool) error {
	begin := time.Now()
	done := during(s.out, "looking at "+s.target.Address)
	sight, why := s.visit(version, addressFor)
	done()
	switch {
	case s.ctx.Err() != nil:
		return s.ctx.Err()
	case sight == deploy.Shown:
		finished(s.out, "Address", s.target.Address+" shows it", begin).write(s.out)
		return nil
	case first && sight == deploy.Elsewhere:
		// null setup can leave the site of before in place until there is something to show.
		finding{mark: warn, what: "Address", text: s.target.Address + " " + why + ".\nVisitors do not get the app yet", fix: "null setup connects the web server to it"}.write(s.out)
		return nil
	}
	fix := "null setup looks at the web server and repairs its part; else ask the host"
	return fmt.Errorf("version %s runs on the server, but %s %s.\nThe deploy itself is complete, so do not repeat it. %s", version, s.target.Address, why, fix)
}

// ---- Words for people ----

// ago says how long something is ago, or lasts.
func ago(d time.Duration) string {
	count := func(n int, unit string) string {
		if n != 1 {
			unit += "s"
		}
		return fmt.Sprintf("%d %s", n, unit)
	}
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		return count(int(d.Minutes()), "minute")
	case d < 48*time.Hour:
		return count(int(d.Hours()), "hour")
	}
	return count(int(d.Hours()/24), "day")
}

func megabytes(n int64) string { return fmt.Sprintf("%.0f MB", float64(n)/1e6) }

// describe names a version with its commit and its age, as far as this computer knows them.
func (s *session) describe(version string) string {
	if version == "" {
		return "none"
	}
	text := version
	if c, ok := s.repo.Of(s.ctx, version); ok {
		text += "  " + c.Subject
	}
	if at, ok := deploy.TimeOf(version); ok {
		text += paint(s.out, faint, ", "+ago(time.Since(at))+" old")
	}
	return text
}
