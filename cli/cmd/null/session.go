package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
)

// Times of the talk with the server. A test shortens them.
var (
	busyFor    = 3 * time.Minute  // to wait for the deploy of somebody else
	ownFor     = 65 * time.Minute // for a command of this call that lost its connection; a migration may take an hour
	silentFor  = 3 * time.Minute  // to wait for a server that does not answer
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
	doubts int // warnings so far
	// agreed reports whether the server is still as the person has seen it. It is asked
	// before each command of the deploy key, also after waiting; nil if nothing was agreed.
	agreed func() error
	// unanswered says that the server may still be working on the last command, or has done
	// it, and has not said so. Until it answers, nobody knows what the command has changed.
	unanswered bool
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
	s.logout()
}

// logout ends the login of the deploy key.
func (s *session) logout() {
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
	if err := writer.Open(s.ctx, !s.unattended, deployIdle); err != nil {
		return s.keyProblem(err)
	}
	fmt.Fprintln(s.out)
	s.writer = writer
	return nil
}

// needsSetup says why the server must not start a version now, or "". Without this check a
// person would hear it only after the upload, or old scripts would do it in their old way.
func needsSetup(scripts string, webServerDiffers bool) string {
	switch {
	case scripts != server.Scripts():
		return "the scripts on the server are not those of this null: null setup brings them up to date"
	case webServerDiffers:
		return "the web server has another PORT or PROXY_SECRET than the settings of the app, so visitors would get an error: null setup changes both together"
	}
	return ""
}

// sentence begins a reason with a capital letter.
func sentence(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

func isLost(err error) bool { _, ok := errors.AsType[*remote.Lost](err); return ok }

func failedWith(err error, code int, text string) bool {
	failed, ok := errors.AsType[*remote.Failed](err)
	return ok && (code == 0 || failed.Code == code) && strings.Contains(failed.Said, text)
}

// isBusy reports whether the server refused a command only because of another deploy.
func isBusy(err error) bool { return failedWith(err, 0, "another deploy is running") }

// nothingRuns reports whether the server says that visitors get no answer.
func nothingRuns(err error) bool { return failedWith(err, 3, "") }

// changed says that the server is not as the person has seen it when they agreed.
type changed struct{ text string }

func (e *changed) Error() string { return e.text }

// isChanged also knows the answer of remote.sh, which looks once more under its lock.
func isChanged(err error) bool {
	_, ok := errors.AsType[*changed](err)
	return ok || failedWith(err, 2, " is live now, and not ") || failedWith(err, 2, "has stopped the app in the meantime")
}

// stoppedSince is an error if a person has stopped the app after another has agreed to a
// deploy or a rollback, which would start it again.
func stoppedSince(before, now deploy.State) error {
	if now.Stopped == "" || now.Stopped == before.Stopped {
		return nil
	}
	return &changed{"a person has stopped the app in the meantime, so nothing more was done, and it stays stopped"}
}

func (s *session) sleep(d time.Duration) error {
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s *session) warn(text string) {
	s.doubts++
	finding{mark: warn, text: text}.brief(s.out)
}

// patient repeats a call while the server is busy with another deploy, up to a limit. busy
// starts the moving line of a call. While it waits there is one line for all of the waiting,
// and again that of the call if one works for longer than a refusal takes.
func (s *session) patient(busy func() (done func()), call func() error) error {
	start := time.Now()
	waiting := func() func() {
		return watch(s.out, func() string { return "waiting for the server" + paint(s.out, faint, "  "+seconds(time.Since(start))) })
	}
	var mu sync.Mutex
	n, done := 0, busy()
	show := func(try int, line func() func()) {
		mu.Lock()
		defer mu.Unlock()
		if try == n {
			done()
			done = line()
		}
	}
	defer func() { mu.Lock(); done(); n = -1; mu.Unlock() }()
	for {
		err := call()
		limit, who := busyFor, "Another deploy, or a restore, is running"
		if s.unanswered {
			limit, who = ownFor, "The server is busy, most likely with what the lost connection had begun"
		}
		if !isBusy(err) || time.Since(start) > limit {
			return err
		}
		mu.Lock()
		n++ // from here on the timer of this call does nothing
		mu.Unlock()
		if n == 1 {
			show(n, func() func() { return func() {} })
			s.warn(fmt.Sprintf("%s. Waiting for its end, up to %s.\nCtrl+C is safe: it stops only the waiting, and the server finishes what it does.", who, minutes(limit)))
			start = time.Now()
			defer s.reader.Close()
		}
		show(n, waiting)
		// Longer each time, up to half a minute, with one login for all the questions: some
		// hosts lock out an address that logs in too often.
		if err := s.sleep(min(max(pause, time.Since(start)/6), 30*time.Second)); err != nil {
			return err
		}
		s.share()
		try := n
		time.AfterFunc(3*time.Second, func() { show(try, busy) })
	}
}

// share makes the questions that follow use one login, until reader.Close. If that does not
// work, each of them logs in for itself.
func (s *session) share() {
	if s.agreed != nil && !s.reader.IsOpen() {
		s.reader.Close()
		_ = s.reader.Open(s.ctx, false, deployIdle)
	}
}

// order runs a command with the deploy key, until it has an answer: it waits for another
// deploy, and after a lost connection it logs in again and repeats the command, which every
// command allows. If the lost one did its work all the same, isDone may say so. busy starts
// the moving line. It must not move while ssh asks for the passphrase.
func (s *session) order(busy func() (done func()), command string, stdin func() io.Reader, isDone func() (bool, error)) (out, said string, err error) {
	s.unanswered = false
	for {
		if err := s.login(); err != nil {
			return "", "", err
		}
		err = s.patient(busy, func() (err error) {
			if s.agreed != nil {
				if err := s.agreed(); err != nil {
					return err
				}
			}
			var input io.Reader
			if stdin != nil {
				input = stdin()
			}
			before := s.unanswered
			s.unanswered = true
			out, said, err = s.writer.Ask(s.ctx, input, command)
			switch {
			case failedWith(err, 2, ""), failedWith(err, 1, "in the folder of the app"):
				s.unanswered = before // refused, or without the lock: this try has done nothing
			case err == nil, failedWith(err, 1, ""), failedWith(err, 3, ""):
				s.unanswered = false // it had the lock, so an earlier try is over too
			}
			return err
		})
		if !isLost(err) {
			return out, said, err
		}
		s.logout()
		if s.losses++; s.losses > maxLosses {
			return out, said, err
		}
		s.warn("The connection broke. Asking the server what is true now.")
		if waitErr := s.waitForServer(); waitErr != nil {
			return out, said, waitErr
		}
		if isDone != nil {
			done, doneErr := isDone()
			if done {
				s.unanswered = false
			}
			if doneErr != nil || done {
				return "", "", doneErr
			}
		}
		if !s.unattended {
			s.warn("The server answers again. To go on, it needs your passphrase once more.")
		}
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

// confirm asks the person to type the name of the app. Nothing else agrees, except the key
// without a passphrase that a person has made for unattended deploys, and that only as long
// as there is nothing to think about.
func (s *session) confirm(what string) error {
	fmt.Fprintln(s.out)
	if s.unattended {
		if s.doubts > 0 {
			return errors.New("a person has to look at the warning above, so nothing was sent to the server: null deploy, in a terminal")
		}
		return nil
	}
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
	case sight == deploy.Odd:
		finding{mark: warn, what: "Address", text: s.target.Address + " " + why, fix: "look at the page in a browser, and at null logs --errors"}.write(s.out)
		return nil
	}
	// Somebody may have deployed since, or it may have crashed: then the address is right.
	st, err := s.state(s.ctx)
	switch {
	case err != nil:
		return fmt.Errorf("%s %s.\nThe switch to %s was complete, but the server does not say how it is now (%w).\nLook at null status", s.target.Address, why, version, err)
	case st.Live != version:
		return fmt.Errorf("the switch to %s was complete, but %s is live now: somebody else has changed it since", version, orNothing(st.Live))
	case !st.Running:
		return fmt.Errorf("the switch to %s was complete, but it does not run at this moment%s.\nLook at null status and null logs", version, s.lastError())
	case first && sight == deploy.Elsewhere:
		// null setup can leave the site of before in place until there is something to show.
		finding{mark: warn, what: "Address", text: s.target.Address + " " + why + ".\nVisitors do not get the app yet", fix: "null setup connects the web server to it"}.write(s.out)
		return nil
	}
	why = explained(why, sight, st)
	fix := "null setup looks at the web server and repairs its part; else ask the host"
	return fmt.Errorf("version %s runs on the server, but %s %s.\nThe deploy itself is complete, so do not repeat it. %s", version, s.target.Address, why, fix)
}

// explained adds the reason why the web server does not reach an app that runs, if it is known.
func explained(why string, sight deploy.Sight, st deploy.State) string {
	if sight == deploy.Starting && st.WebServerDiffers {
		why += ". PORT is not the same in .env and in .htaccess"
	}
	return why
}

// lastError is what the app wrote last before it ended, or "". It is what a person needs to
// know if it does not run.
func (s *session) lastError() string {
	_, crashes, err := (&logReader{session: s}).fetch(1)
	if err != nil {
		return ""
	}
	for _, line := range slices.Backward(crashes) {
		if !startsAgain.MatchString(line) && strings.TrimSpace(line) != "" {
			return ". The last line of its errors:\n" + oneLine(line)
		}
	}
	return ""
}

// startsAgain is a line of run.sh, and not of the app.
var startsAgain = regexp.MustCompile(`^[-0-9TZ:]+ the app ended with exit code `)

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

// minutes is for a limit, which ago would round to hours.
func minutes(d time.Duration) string {
	if d < time.Minute {
		return seconds(d)
	}
	return fmt.Sprintf("%.0f minutes", d.Minutes())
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
