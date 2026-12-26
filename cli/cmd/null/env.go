package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/setup"
)

// inHistory is for a value that somebody has typed as an argument.
const inHistory = "If that was a real value, it is now in the history of your shell. If it is secret, change it where it comes from"

func envCommand(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		return onServer("env", stdout, stderr, false, (*serverCommand).listSettings)
	case args[0] != "set" && args[0] != "remove":
		return refuse(stderr, "env", args[0])
	case len(args) == 1:
		complain(stderr, "null env "+args[0]+" needs the name of a setting, such as null env "+args[0]+" SMTP_URL")
		return 2
	case len(args) > 2:
		// Perhaps the value itself, so it is not repeated. It is in the history of the shell.
		complain(stderr, "null env "+args[0]+" takes only a name. A value does not belong on the command line, where other programs can see it: null asks for it.\n"+inHistory)
		return 2
	case strings.Contains(args[1], "="):
		complain(stderr, "null env "+args[0]+" takes only the name of a setting, without = and a value: null asks for the value.\n"+inHistory)
		return 2
	}
	return onServer("env "+args[0], stdout, stderr, true, func(c *serverCommand) error {
		names, err := project.EnvironmentNames(c.root)
		if err != nil {
			return err
		}
		if err := checkName(args[0], args[1], names); err != nil {
			return err
		}
		if args[0] == "set" {
			return c.setSetting(args[1])
		}
		return c.removeSetting(args[1])
	})
}

// managed are the settings that have to be the same in .env and in .htaccess.
var managed = []string{"PORT", "PROXY_SECRET"}

// unused are for a computer on which people develop: on a server they do nothing.
var unused = map[string]string{
	"WEB_PORT": "only null dev uses WEB_PORT",
	"LOG_FILE": "on a server the log is always in logs/app.log, in the folder of the app",
}

func checkName(what, name string, known []string) error {
	if what == "remove" {
		return nil // also one that the app no longer knows
	}
	if !slices.Contains(known, name) {
		hint := ""
		if near := nearest(name, known); near != "" {
			hint = ". Did you mean " + near + "?"
		}
		return fmt.Errorf("the app does not know a setting with this name: it is not in .env.example%s", hint)
	}
	if why := unused[name]; why != "" {
		return errors.New(why)
	}
	if slices.Contains(managed, name) {
		return fmt.Errorf("%s must be the same for the app and for the web server, so null setup makes it.\nFor a new one: null env remove %s, and then null setup", name, name)
	}
	return nil
}

func nearest(name string, known []string) string {
	best, distance := "", 4
	for _, k := range known {
		if d := editDistance(strings.ToUpper(name), k); d < distance {
			best, distance = k, d
		}
	}
	return best
}

// account connects with the normal access of the person.
func (c *serverCommand) account() (*setup.Account, func(), error) {
	t, err := remote.LoadTarget(c.root)
	if err != nil {
		return nil, nil, err
	}
	keys, err := remote.KeysFor(c.module, t)
	if err != nil {
		return nil, nil, err
	}
	if !keys.Knows() {
		return nil, nil, errors.New("nobody has confirmed the key of the server on this computer yet: null setup does it")
	}
	conn := remote.Normal(t, keys.KnownHosts())
	if err := conn.Open(c.ctx, c.terminal != nil, idle); err != nil {
		return nil, nil, loginProblem(err, t, keys)
	}
	return &setup.Account{Conn: conn, Folder: t.Folder, Web: t.WebFolder}, conn.Close, nil
}

func (c *serverCommand) listSettings() error {
	names, err := project.EnvironmentNames(c.root)
	if err != nil {
		return err
	}
	account, end, err := c.account()
	if err != nil {
		return err
	}
	defer end()
	done := during(c.out, "asking the server")
	present, _, err := account.List(c.ctx)
	var now setup.Standing
	if err == nil {
		now, err = account.Standing(c.ctx)
	}
	done()
	if err != nil {
		return err
	}
	needed := append([]string{"ENV", "BASE_URL", "PORT", "APP_KEY", "PROXY_SECRET"}, c.settings.Environment()...)
	for _, name := range names {
		if unused[name] != "" && !present[name] {
			continue
		}
		value, there := present[name]
		m, text := unchecked, "not set"
		switch {
		case value:
			m, text = fine, "set"
		case slices.Contains(needed, name) && there:
			m, text = problem, "empty, but needed"
		case slices.Contains(needed, name):
			m, text = problem, "missing"
		case there:
			text = "empty"
		}
		if value && unused[name] != "" {
			m, text = warn, "set, but "+unused[name]
		}
		c.setting(m, name, text)
	}
	var unknown []string
	for name := range present {
		if !slices.Contains(names, name) {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	for _, name := range unknown {
		c.setting(warn, name, "is on the server, but this version of the app does not know it")
	}
	if now.Stopped {
		fmt.Fprintln(c.out)
		finding{mark: warn, text: "A person has stopped the app: null restart starts it"}.brief(c.out)
	}
	why := needsSetup(now.Scripts, now.WebDiffers)
	if why == "" && now.Due && !now.Stopped {
		why = "the settings have changed since the last good start of the app: null restart"
	}
	if why != "" {
		fmt.Fprintln(c.out)
		finding{mark: warn, text: sentence(why)}.brief(c.out)
	}
	return nil
}

func (c *serverCommand) setting(m mark, name, text string) {
	fmt.Fprintf(c.out, "%s %-18s %s\n", m.on(c.out), name, text)
}

func (c *serverCommand) setSetting(name string) error {
	value := ""
	if !isTerminal(os.Stdin) { // from a pipe or a file
		const most = 64 << 10
		content, err := io.ReadAll(io.LimitReader(os.Stdin, most+1))
		if err != nil {
			return err
		}
		if len(content) > most {
			return fmt.Errorf("the value of %s is longer than 64 KB, so it was not saved: is it the right file?", name)
		}
		// echo and most files have one end of line behind the value.
		value = strings.TrimSuffix(strings.TrimSuffix(string(content), "\n"), "\r")
		if err := setup.CheckValue(name, value); err != nil {
			return err
		}
	}
	account, end, err := c.account()
	if err != nil {
		return err
	}
	defer end()
	if value != "" {
		if _, err := account.Set(c.ctx, name, value); err != nil {
			return err
		}
		finding{mark: fine, text: name + " is saved on the server"}.brief(c.out)
	} else if _, err := c.askSetting(account, name, false); err != nil {
		return err
	}
	if name == "DATABASE_URL" || name == "BACKUP_PG_DUMP" {
		done := during(c.out, "asking the database")
		notes, err := account.Database(c.ctx)
		done()
		if err != nil {
			return err
		}
		for _, note := range notes {
			c.note(note)
		}
	}
	_, live, err := account.List(c.ctx)
	if err != nil {
		return err
	}
	return c.offerRestart(account, live)
}

func (c *serverCommand) removeSetting(name string) error {
	account, end, err := c.account()
	if err != nil {
		return err
	}
	defer end()
	present, live, err := account.List(c.ctx)
	if err != nil {
		return err
	}
	if _, there := present[name]; !there {
		return fmt.Errorf("%s is not on the server", remote.Printable(name))
	}
	needed := append([]string{"ENV", "BASE_URL", "PORT", "APP_KEY", "PROXY_SECRET"}, c.settings.Environment()...)
	if slices.Contains(needed, name) {
		fmt.Fprintf(c.out, "%s %s\n", warn.on(c.out), "The app needs "+name+". What runs goes on, but it cannot start again without it.")
	}
	fmt.Fprintln(c.out, "Nobody can get the value back: null has no copy.")
	agreed, err := c.terminal.Yes(c.ctx, "Remove "+name+" from the server?")
	if err != nil {
		return err
	}
	if !agreed {
		return errStopped
	}
	if _, err := account.Remove(c.ctx, name); err != nil {
		return err
	}
	finding{mark: fine, text: name + " is removed"}.brief(c.out)
	switch {
	case slices.Contains(managed, name):
		fmt.Fprintf(c.out, "Now run %s: it makes a new one, and restarts the app.\n", paint(c.out, cyan, "null setup"))
		return nil
	case slices.Contains(needed, name):
		return nil // a restart would fail
	}
	return c.offerRestart(account, live)
}
