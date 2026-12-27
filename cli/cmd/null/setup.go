package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
	"github.com/zf201/nullstack/cli/internal/setup"
)

// visitor asks the address of an app. A test lets it accept a certificate of its own.
var visitor = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// idle is how long the login of a person stays usable while they read and type.
const idle = 10 * time.Minute

// errStopped says that a person did not agree. It is no failure of null.
var errStopped = errors.New("stopped, nothing was changed")

// serverCommand is what setup and env have in common: a project, a person if there is one,
// and signals that end it.
type serverCommand struct {
	ctx          context.Context
	root         string
	module, name string
	settings     project.Settings
	terminal     *remote.Terminal // nil if there is none
	out          io.Writer        // what the person reads
	unattended   bool             // nobody is asked: see null deploy --unattended
}

// onServer runs a command and says how it ended.
func onServer(name string, stdout, stderr io.Writer, needsPerson bool, run func(*serverCommand) error) int {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // as nohup does
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	err := func() error {
		c := &serverCommand{ctx: ctx, out: stdout}
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		if c.root, err = project.Find(wd); err != nil {
			return err
		}
		if c.terminal, err = remote.OpenTerminal(); err == nil {
			defer c.terminal.Close()
			// What a person agrees to has to be on the screen, wherever the output goes.
			if w, ok := stdout.(*console); needsPerson && ok && !isTerminal(w.w.(*os.File)) {
				c.out = newConsole(c.terminal.File(), nil)
			}
		} else if needsPerson {
			return remote.ErrNoTerminal
		}
		if c.module, c.name, err = project.Module(c.root); err != nil {
			return err
		}
		if c.settings, err = project.ReadSettings(c.root); err != nil {
			return err
		}
		return run(c)
	}()
	switch {
	case err == nil:
		return 0
	case ctx.Err() != nil:
		complain(stderr, "stopped")
		return 130 // as a shell reports Ctrl+C
	}
	// The error can repeat what a server or a file of the project says.
	message := remote.Printable(err.Error())
	switch {
	case errors.Is(err, remote.ErrNoTerminal):
		complain(stderr, "null "+name+": "+message)
		return 2
	case errors.Is(err, project.ErrOutside):
		complain(stderr, message)
		return 2
	}
	complain(stderr, message)
	return 1
}

func setupCommand(args []string, stdout, stderr io.Writer) int {
	var dryRun, unattended bool
	for _, arg := range args {
		switch arg {
		case "--dry-run":
			dryRun = true
		case "--unattended":
			unattended = true
		default:
			return refuse(stderr, "setup", arg)
		}
	}
	return onServer("setup", stdout, stderr, true, func(c *serverCommand) error { return c.setup(dryRun, unattended) })
}

func (c *serverCommand) setup(dryRun, unattended bool) error {
	fmt.Fprintf(c.out, "%s\n%s\n\n", paint(c.out, bold, "Prepare a server for "+c.name),
		"Some questions first. Nothing changes before you have seen the whole list and agreed.")
	target, known, err := c.askTarget()
	if err != nil {
		return err
	}
	keys, err := remote.KeysFor(c.module, target)
	if err != nil {
		return err
	}
	if unattended && keys.Public(server.Deploy) != "" && !keys.Open(c.ctx, server.Deploy) {
		return fmt.Errorf("the deploy key of this computer has a passphrase, so nothing can deploy unattended with it.\nFor a key without one: delete deploy and deploy.pub in %s, and run null setup --unattended again", keys.Folder)
	}
	hostKey, knownHosts, forget, err := c.askHostKey(target, keys)
	if err != nil {
		return err
	}
	defer forget()

	conn := remote.Normal(target, knownHosts)
	if err := conn.Open(c.ctx, true, idle); err != nil {
		return loginProblem(err, target, keys)
	}
	defer conn.Close()
	finding{mark: fine, what: "Connection", text: target.User + "@" + target.Host}.write(c.out)

	address, _ := url.Parse(target.Address)
	greeting, err := setup.Greet(c.ctx, conn, address.Hostname())
	if err != nil {
		return err
	}
	if err := c.suits(greeting); err != nil {
		return err
	}
	target.Arch = greeting.Arch
	if !known {
		if err := c.askFolders(&target, greeting); err != nil {
			return err
		}
	}
	if err := target.Check(); err != nil {
		return err
	}

	s := &setup.Setup{Root: c.root, Module: c.module, Name: c.name, Target: target, Settings: c.settings, Keys: keys, HostKey: hostKey,
		Account: &setup.Account{Conn: conn, Folder: target.Folder, Web: target.WebFolder}, Terminal: c.terminal, HTTP: visitor,
		Unattended: unattended}
	done := during(c.out, "looking at the server")
	err = s.Look(c.ctx)
	done()
	if err != nil {
		return err
	}
	problems := 0
	for _, note := range s.Notes() {
		c.note(note)
		if note.Kind == setup.Problem {
			problems++
		}
	}
	if problems > 0 {
		return errors.New("the server is not ready for null, so nothing was changed. Solve what has a ✗, and run null setup again")
	}

	if s.Broken() != "" && !dryRun {
		if back, err := c.offerOld(s); err != nil || back {
			return err
		}
	}
	if s.ShowsSite() {
		if s.Later, err = c.askLater(s); err != nil {
			return err
		}
	}

	steps, err := s.Steps()
	if err != nil {
		return err
	}
	missing := s.Missing()
	c.plan(steps, missing)
	if dryRun {
		fmt.Fprintf(c.out, "\nThis was only a look: nothing was changed.\n")
		return nil
	}
	if len(steps)+len(missing) > 0 {
		fmt.Fprintln(c.out)
		if agreed, err := c.terminal.Yes(c.ctx, "Do all of this?"); err != nil {
			return err
		} else if !agreed {
			return errStopped
		}
		fmt.Fprintln(c.out)
	}
	for _, step := range steps {
		if err := c.do(step); err != nil {
			if c.ctx.Err() != nil {
				return err
			}
			return fmt.Errorf("%s: %w\nWhat has a ✓ is done and stays. null setup can run again, and goes on from there", step.Name, err)
		}
	}
	if err := c.askSettings(s, missing); err != nil {
		return err
	}
	return c.finish(s)
}

// offerOld asks whether what visitors saw before null setup should come back.
func (c *serverCommand) offerOld(s *setup.Setup) (back bool, err error) {
	fmt.Fprintf(c.out, "\nVisitors see an error now: %s.\nnull can put everything in the web folder back as it was before null setup.\nThe app is then not connected.\n\n", s.Broken())
	if back, err = c.terminal.Yes(c.ctx, "Put the old state back?"); err != nil || !back {
		return false, err
	}
	text, err := s.Restore(c.ctx)
	if err != nil {
		return false, err
	}
	finding{mark: fine, what: "Web folder", text: text}.write(c.out)
	fmt.Fprintf(c.out, "\nWhen the reason for the error is gone, %s connects the app again.\n", paint(c.out, cyan, "null setup"))
	return true, nil
}

// askLater asks whether a site that visitors see stays until there is an app to show.
func (c *serverCommand) askLater(s *setup.Setup) (bool, error) {
	fmt.Fprintf(c.out, `
This folder already shows a site: %s.
It can stay visible until the app is live. Then null setup prepares everything else now,
and connects the web server when you run it again after the first null deploy.
If you connect it now, visitors see "Starting, one moment." until that deploy.

`, s.Site())
	now, err := c.yesOrNo("Connect the web server now? yes or no", "no")
	return !now, err
}

// yesOrNo asks until the answer is one of the two.
func (c *serverCommand) yesOrNo(question, preset string) (bool, error) {
	for {
		text, err := c.terminal.Ask(c.ctx, question, preset)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(text) {
		case "yes", "y":
			return true, nil
		case "no", "n":
			return false, nil
		}
	}
}

// askTarget returns what deploy.json has, or asks. known is false if somebody still has to
// name the folders.
func (c *serverCommand) askTarget() (t remote.Target, known bool, err error) {
	t, err = remote.LoadTarget(c.root)
	switch {
	case errors.Is(err, remote.ErrNoTarget):
	case err != nil:
		return t, false, err
	default:
		hostName, _, _, err := remote.Resolve(c.ctx, t.Host)
		if err != nil {
			return t, false, err
		}
		host, leads := t.Host, t.HostName
		if leads == "" {
			leads = t.Host
		} else {
			host += " (" + leads + ")"
		}
		fmt.Fprintf(c.out, "%s says:\n  %s\n  %s@%s, port %d\n  web folder %s\n  app folder %s\n\n", remote.TargetFile, t.Address, t.User, host, t.Port, t.WebFolder, t.Folder)
		preset := "yes"
		if !strings.EqualFold(hostName, leads) {
			finding{mark: warn, text: fmt.Sprintf("Your ssh config leads %s to %s, and not to %s. If that is right, answer no,\n  and then take what is suggested", t.Host, remote.Printable(hostName), leads)}.brief(c.out)
			preset = ""
		}
		if setup.Tracked(c.root) {
			finding{mark: warn, text: remote.TargetFile + " is in the git repository, so it may be from somebody else. Is this your server?\n  To take it out: git rm --cached " + remote.TargetFile}.brief(c.out)
			preset = ""
		}
		right, err := c.yesOrNo("Is this right? yes or no", preset)
		if err != nil {
			return t, false, err
		}
		if right {
			fmt.Fprintln(c.out)
			return t, true, nil
		}
	}

	if t.Address, err = ask(c, "Address of the app, such as https://shop.example.com", t.Address, remote.ParseAddress); err != nil {
		return t, false, err
	}
	address, _ := url.Parse(t.Address)
	preset := t.Host
	if preset == "" {
		preset = address.Hostname()
	}
	typed := "" // a user before the @
	t.Host, err = ask(c, "Server for ssh", preset, func(s string) (string, error) {
		name, host, both := strings.Cut(s, "@")
		if !both {
			name, host = "", s
		} else if err := remote.CheckUser(name); err != nil {
			return "", err
		}
		typed = name
		return host, remote.CheckHost(host)
	})
	if err != nil {
		return t, false, err
	}
	hostName, user, port, err := remote.Resolve(c.ctx, t.Host)
	if err != nil {
		return t, false, err
	}
	t.HostName = ""
	if !strings.EqualFold(hostName, t.Host) {
		t.HostName = hostName
	}
	if t.User != "" {
		user, port = t.User, t.Port
	} else if user == os.Getenv("USER") {
		user = "" // ssh found none; the name on this computer is rarely the one on the server
	}
	if typed != "" {
		t.User = typed
	} else if t.User, err = ask(c, "User on the server", user, func(s string) (string, error) { return s, remote.CheckUser(s) }); err != nil {
		return t, false, err
	}
	number, err := ask(c, "Port of ssh", strconv.Itoa(port), func(s string) (string, error) {
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 65535 {
			return "", errors.New("this must be a number up to 65535")
		}
		return s, nil
	})
	if err != nil {
		return t, false, err
	}
	t.Port, _ = strconv.Atoi(number)
	fmt.Fprintln(c.out)
	return t, false, nil
}

// ask asks until the answer is good.
func ask(c *serverCommand, question, preset string, check func(string) (string, error)) (string, error) {
	for {
		text, err := c.terminal.Ask(c.ctx, question, preset)
		if err != nil {
			return "", err
		}
		if text == "" {
			continue
		}
		good, err := check(text)
		if err == nil {
			return good, nil
		}
		finding{mark: warn, text: err.Error()}.brief(c.out)
	}
}

// brief is a finding without a name.
func (f finding) brief(w io.Writer) { fmt.Fprintf(w, "%s %s\n", f.mark.on(w), f.text) }

// askHostKey makes sure that a person has confirmed the key of the server, once. key is nil
// if that was earlier. forget removes the file, if it is only for this call.
func (c *serverCommand) askHostKey(t remote.Target, keys remote.Keys) (key *remote.HostKey, file string, forget func(), err error) {
	if keys.Knows() {
		return nil, keys.KnownHosts(), func() {}, nil
	}
	done := during(c.out, "asking "+t.Host+" for its key")
	shown, err := remote.AskHostKey(c.ctx, t)
	done()
	if err != nil {
		return nil, "", nil, err
	}
	fmt.Fprintf(c.out, `Is this really your server? It shows this key (%s):

  %s

Compare it with the one that the host shows in its control panel or its help. If
you find none there, ask. Whoever sits in between would get your settings.

`, shown.Kind, paint(c.out, bold, shown.Fingerprint))
	agreed, err := c.terminal.Yes(c.ctx, "Is it the right key?")
	if err != nil {
		return nil, "", nil, err
	}
	if !agreed {
		return nil, "", nil, errStopped
	}
	fmt.Fprintln(c.out)
	folder, err := os.MkdirTemp("", "null-host-")
	if err != nil {
		return nil, "", nil, err
	}
	forget = func() { os.RemoveAll(folder) }
	if file, err = shown.TryKnownHosts(folder); err != nil {
		forget()
		return nil, "", nil, err
	}
	return &shown, file, forget, nil
}

func loginProblem(err error, t remote.Target, keys remote.Keys) error {
	lost, ok := errors.AsType[*remote.Lost](err)
	switch {
	case ok && strings.Contains(lost.Said, "Permission denied"):
		return fmt.Errorf("the server does not let you in as %s.\nnull uses your normal access here, so this has to work first: ssh -p %d %s@%s", t.User, t.Port, t.User, t.Host)
	case ok && strings.Contains(lost.Said, "Host key verification failed"):
		return fmt.Errorf("%w.\nEither the host has changed it, or this is another server. Ask the host. If the change is right, delete %s and run null setup again", err, keys.KnownHosts())
	}
	return err
}

func (c *serverCommand) suits(g setup.Greeting) error {
	if g.Arch == "" {
		return fmt.Errorf("this server is %q, and null can only deploy to Linux on x86_64 or aarch64", g.System)
	}
	if len(g.Missing) > 0 {
		return fmt.Errorf("this server lacks programs that null needs: %s.\nAsk the host for them", strings.Join(g.Missing, ", "))
	}
	finding{mark: fine, what: "Server", text: g.System + ", with all programs that null needs"}.write(c.out)
	return nil
}

func (c *serverCommand) askFolders(t *remote.Target, g setup.Greeting) error {
	fmt.Fprintln(c.out)
	preset := t.WebFolder
	if preset == "" {
		preset = g.WebFolder
	}
	web, err := ask(c, "Web folder of this domain", preset, func(s string) (string, error) {
		s = strings.TrimPrefix(s, "~/")
		if !path.IsAbs(s) {
			s = path.Join(g.Home, s)
		}
		return path.Clean(s), nil
	})
	if err != nil {
		return err
	}
	t.WebFolder = web
	if t.Folder == "" {
		t.Folder = path.Join(g.Home, "apps", c.name)
	}
	fmt.Fprintln(c.out)
	return nil
}

func (c *serverCommand) note(n setup.Note) {
	finding{mark: map[setup.Kind]mark{setup.Fine: fine, setup.Warning: warn, setup.Problem: problem}[n.Kind], what: n.What, text: n.Text, fix: n.Fix}.write(c.out)
}

// plan is the whole list of changes.
func (c *serverCommand) plan(steps []setup.Step, missing []string) {
	if len(steps)+len(missing) == 0 {
		fmt.Fprintf(c.out, "\nEverything is as it should be, there is nothing to change.\n")
		return
	}
	fmt.Fprintf(c.out, "\n%s\n", paint(c.out, bold, "What null setup will do"))
	indent := func(text string) string { return strings.ReplaceAll(text, "\n", "\n    ") }
	where := ""
	for _, step := range steps {
		if len(step.Changes) == 0 {
			continue
		}
		if step.Where != where {
			where = step.Where
			fmt.Fprintf(c.out, "\n%s\n", where)
		}
		for _, change := range step.Changes {
			fmt.Fprintf(c.out, "  - %s\n", indent(change))
		}
		if step.Loses != "" {
			fmt.Fprintf(c.out, "  %s %s\n", warn.on(c.out), paint(c.out, amber, indent(step.Loses)))
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(c.out, "\nAt the end\n  - ask you for %s.\n    You can leave each of them for later\n", strings.Join(missing, ", "))
	}
}

func (c *serverCommand) do(step setup.Step) error {
	begin := time.Now()
	done := func() {}
	if step.Asks {
		fmt.Fprintf(c.out, "\nThink of a passphrase for the deploy key, and keep it where you keep passwords.\nEach deploy asks for it, so that no program can deploy in your name.\nIt cannot be empty, whatever ssh-keygen says.\n\n")
	} else {
		done = during(c.out, strings.ToLower(step.Name[:1])+step.Name[1:])
	}
	text, err := step.Run(c.ctx)
	for step.Asks && errors.Is(err, remote.ErrNoPassphrase) {
		finding{mark: warn, text: err.Error()}.brief(c.out)
		text, err = step.Run(c.ctx)
	}
	done()
	if step.Asks {
		fmt.Fprintln(c.out)
	}
	if err != nil {
		return err
	}
	first, rest, more := strings.Cut(text, "\n")
	f := finding{mark: fine, what: step.Name, text: first}
	if time.Since(begin) > time.Second && !step.Asks {
		f = finished(c.out, step.Name, first, begin)
	}
	if more {
		f.text += "\n" + rest
	}
	f.write(c.out)
	return nil
}

// askSettings asks for what production needs, and saves each value at once, so that nothing
// is lost if the person stops.
func (c *serverCommand) askSettings(s *setup.Setup, missing []string) error {
	if len(missing) == 0 {
		return nil
	}
	fmt.Fprintf(c.out, "\n%s\n%s\n\n", paint(c.out, bold, "Settings that only you know"),
		"You do not see what you type. Press Enter to leave one for later.")
	set := false
	for i, name := range missing {
		if i > 0 {
			fmt.Fprintln(c.out)
		}
		saved, err := c.askSetting(s.Account, name, true)
		if err != nil {
			return err
		}
		set = set || saved
	}
	if live := s.Live(); live != "" && set {
		return c.offerRestart(s.Account, live)
	}
	return nil
}

// askSetting asks until the value looks right. optional lets the person leave it.
func (c *serverCommand) askSetting(a *setup.Account, name string, optional bool) (saved bool, err error) {
	if hint := setup.Hint(name); hint != "" {
		fmt.Fprintf(c.out, "%s\n", paint(c.out, faint, hint))
	}
	for {
		value, err := c.terminal.Hidden(c.ctx, name)
		if err != nil {
			return false, err
		}
		if value == "" {
			if optional {
				return false, nil
			}
			return false, errStopped
		}
		if err := setup.CheckValue(name, value); err != nil {
			finding{mark: warn, text: err.Error()}.brief(c.out)
			continue
		}
		if _, err := a.Set(c.ctx, name, value); err != nil {
			return false, err
		}
		finding{mark: fine, text: name + " is saved on the server"}.brief(c.out)
		return true, nil
	}
}

// offerRestart restarts the live version if the person wants it: only then it reads its new
// settings.
func (c *serverCommand) offerRestart(a *setup.Account, live string) error {
	if live == "" {
		fmt.Fprintln(c.out, "No version is live yet, so the first deploy will use it.")
		return nil
	}
	now, err := a.Standing(c.ctx)
	if err != nil {
		return err
	}
	if now.Stopped {
		fmt.Fprintln(c.out, "The app is stopped, and reads it when you start it: null restart.")
		return nil
	}
	if why := needsSetup(now.Scripts, now.WebDiffers); why != "" {
		finding{mark: warn, text: "The app reads it only after a restart, which is not possible now: " + why}.brief(c.out)
		return nil
	}
	if c.terminal == nil {
		fmt.Fprintln(c.out, "The app reads it only after a restart.")
		return nil
	}
	fmt.Fprintln(c.out)
	agreed, err := c.terminal.Yes(c.ctx, "The app reads this only after a restart, which visitors do not notice. Restart it now?")
	if err != nil {
		return err
	}
	if !agreed {
		fmt.Fprintln(c.out, "Not restarted. The next null deploy, null restart or null setup does it.")
		return nil
	}
	begin := time.Now()
	done := during(c.out, "restarting the app")
	err = a.Restart(c.ctx)
	done()
	if err != nil {
		if isLost(err) {
			return fmt.Errorf("%w\nThe settings are saved. The server finishes a restart alone; null status shows how the app is", err)
		}
		return fmt.Errorf("the settings are saved, but %w", restartProblem(err))
	}
	live = c.restarted(a, live)
	finished(c.out, "Restart", live, begin).write(c.out)
	s, err := c.session()
	if err != nil {
		return err
	}
	defer s.close()
	return s.addressShows(live, true) // the web server may still wait for a second null setup
}

func (c *serverCommand) finish(s *setup.Setup) error {
	done := during(c.out, "looking at the result")
	todo, err := s.Todo(c.ctx)
	done()
	if err != nil {
		return err
	}
	title, next := "The server is ready.", "\n  "+paint(c.out, cyan, "null deploy")+"\n"
	if len(todo) > 0 {
		title, next = "The server is prepared. This is still missing:", "\nThen: "+paint(c.out, cyan, "null deploy")+"\n"
	}
	if s.Live() != "" { // an app that is online already needs no deploy for this
		title, next = "Everything is in place, and "+s.Live()+" is live.", ""
		if len(todo) > 0 {
			title = s.Live() + " is live. This is still missing:"
		}
	}
	fmt.Fprintf(c.out, "\n%s\n", paint(c.out, bold, title))
	if len(todo) > 0 {
		fmt.Fprintln(c.out)
	}
	for _, note := range todo {
		c.note(note)
	}
	fmt.Fprint(c.out, next)
	c.afterDeploy(s)
	if advice := s.Advice(); len(advice) > 0 {
		fmt.Fprintln(c.out)
		for _, note := range advice {
			c.note(note)
		}
	}
	return nil
}

// afterDeploy says that visitors do not see the app before another null setup.
func (c *serverCommand) afterDeploy(s *setup.Setup) {
	if s.Later {
		fmt.Fprintf(c.out, "\nThe site stays visible. After the first null deploy, run %s again: it connects the\nweb server, and from then on visitors see the app.\n", paint(c.out, cyan, "null setup"))
	}
}
