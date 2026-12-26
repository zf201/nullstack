// Package setup prepares a hosting account for an app, and changes its settings there. It
// looks first and says what it would change; every step can be repeated.
package setup

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
)

//go:embed setup.sh
var script string

// Runner runs a command on the server: a *remote.Connection.
type Runner interface {
	Run(ctx context.Context, stdin io.Reader, stdout io.Writer, command string) error
}

// Account is the account on the server, seen through the normal access of a person.
type Account struct {
	Conn   Runner
	Folder string // of the app
	Web    string // folder
}

// facts are what setup.sh tells: a name can come several times.
type facts map[string][]string

func (f facts) one(name string) string {
	if len(f[name]) == 0 {
		return ""
	}
	return f[name][0]
}

func (f facts) yes(name string) bool { return f.one(name) == "yes" }

// call runs a function of setup.sh. The script and its arguments are the input of bash.
func (a *Account) call(ctx context.Context, what string, args ...string) (facts, error) {
	return a.send(ctx, nil, what, args...)
}

// send is call for a function that reads a stream: it comes right behind the script.
func (a *Account) send(ctx context.Context, stream io.Reader, what string, args ...string) (facts, error) {
	if stream == nil {
		return a.answer(ctx, strings.NewReader(a.order(" < /dev/null", what, args)))
	}
	// bash reads its own input by the letter, so nothing of the stream is lost.
	return a.answer(ctx, io.MultiReader(strings.NewReader(a.order("", what, args)), stream))
}

// attended is send for a step that must not go on alone when this program ends or the
// connection breaks. The input stays open until the step ends, and has a sign of life every few
// seconds. attend in setup.sh reads it. stream may be nil.
func (a *Account) attended(ctx context.Context, stream io.Reader, what string, args ...string) (facts, error) {
	// A pipe of its own: exec would wait for the end of any other reader.
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex // of w
	write := func(parts ...[]byte) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, part := range parts {
			if _, err := w.Write(part); err != nil {
				return false
			}
		}
		return true
	}
	sent, over := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sent)
		if !write([]byte(a.order("", what, args))) || stream == nil {
			return
		}
		for buffer := make([]byte, 256<<10); ; {
			n, err := stream.Read(buffer)
			if n > 0 && !write([]byte(strconv.Itoa(n)+"\n"), buffer[:n]) {
				return
			}
			if errors.Is(err, io.EOF) {
				write([]byte("0\n"))
				return
			}
			if err != nil {
				w.Close() // as if the connection had ended
				return
			}
		}
	}()
	go func() {
		alive := time.NewTicker(5 * time.Second)
		defer alive.Stop()
		for {
			select {
			case <-over:
				return
			case <-alive.C:
				// While a part of the stream is on its way, this waits.
				if !write([]byte(".\n")) {
					return
				}
			}
		}
	}()
	f, err := a.answer(ctx, r)
	close(over)
	r.Close() // ends a write that waits
	if err == nil {
		<-sent // so that the caller can read the rest of the stream
	}
	w.Close()
	return f, err
}

// order is the script with one step of it. Between { and }, bash runs nothing before it has
// all of it. So a value that a broken connection has cut is never saved.
func (a *Account) order(input, what string, args []string) string {
	var text strings.Builder
	text.WriteString(script + "\n{\nmain")
	for _, arg := range append([]string{a.Folder, a.Web, what}, args...) {
		text.WriteString(" " + server.ShellQuote(arg))
	}
	text.WriteString(input + "\nexit\n}\n")
	return text.String()
}

// answer runs what stdin has, and reads what it tells.
func (a *Account) answer(ctx context.Context, stdin io.Reader) (facts, error) {
	var out remote.Limited
	err := a.Conn.Run(ctx, stdin, &out, "bash --noprofile --norc -s")
	if out.Over() {
		return nil, remote.ErrTooMuch
	}
	found := facts{}
	for line := range strings.Lines(out.String()) {
		// What a .bashrc prints without an end of line may come before.
		_, line, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "@null ")
		if !ok {
			continue
		}
		name, encoded, _ := strings.Cut(line, " ")
		value, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, errors.New("the answer of the server is damaged")
		}
		found[name] = append(found[name], oneLine(string(value)))
	}
	if failed, ok := errors.AsType[*remote.Failed](err); ok && failed.Code == 127 {
		return nil, errors.New("this server has no bash, which null needs")
	}
	return found, err
}

// oneLine makes a value of the server safe to show inside a line of null.
func oneLine(s string) string {
	return strings.NewReplacer("\n", "?", "\t", " ").Replace(remote.Printable(s))
}

// Greeting is what the server says before anybody has named a folder.
type Greeting struct {
	Home      string
	WebFolder string   // a guess, or empty
	Arch      string   // as Go calls it, or empty if there is no build for it
	System    string   // as uname calls it
	Missing   []string // programs
}

// own are the programs that setup.sh needs besides those of the scripts that stay.
var own = []string{"base64", "chgrp", "cmp", "cp", "date", "df", "dirname", "id", "realpath", "rmdir"}

// Greet looks for the first time.
func Greet(ctx context.Context, conn Runner, domain string) (g Greeting, err error) {
	tools := append(server.Tools(), own...)
	slices.Sort(tools)
	f, err := (&Account{Conn: conn}).call(ctx, "hello", append([]string{domain}, slices.Compact(tools)...)...)
	if err != nil {
		return g, err
	}
	g = Greeting{Home: f.one("home"), WebFolder: f.one("web"), System: f.one("system"), Missing: strings.Fields(f.one("missing"))}
	if g.Home == "" {
		return g, errors.New("the server gave no answer that null understands: can this account use a shell?")
	}
	switch g.System {
	case "Linux x86_64":
		g.Arch = "amd64"
	case "Linux aarch64", "Linux arm64":
		g.Arch = "arm64"
	}
	return g, nil
}

// ---- null env ----

// Settings are the names in .env on the server, and whether each has a value.
type Settings map[string]bool

func settingsFrom(f facts) Settings {
	s := Settings{}
	for _, line := range f["setting"] {
		if name, state, ok := strings.Cut(line, " "); ok {
			s[name] = state == "set"
		}
	}
	return s
}

// List returns the settings on the server, and the version that is live, or "".
func (a *Account) List(ctx context.Context) (Settings, string, error) {
	f, err := a.call(ctx, "list")
	return settingsFrom(f), f.one("live"), err
}

var settingName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// Set saves a setting and returns the version that is live, or "": it reads the new value
// only after a restart.
func (a *Account) Set(ctx context.Context, name, value string) (live string, err error) {
	line, err := EnvLine(name, value)
	if err != nil {
		return "", err
	}
	f, err := a.call(ctx, "set", name, line)
	return f.one("live"), err
}

// Remove removes a setting. One that is not there is no error.
func (a *Account) Remove(ctx context.Context, name string) (live string, err error) {
	if !settingName.MatchString(name) {
		return "", fmt.Errorf("%q is not the name of a setting", name)
	}
	f, err := a.call(ctx, "set", name, "")
	return f.one("live"), err
}

// Database says what is wrong with the database at the DATABASE_URL on the server. Empty is
// good, or not known.
func (a *Account) Database(ctx context.Context) ([]Note, error) {
	f, err := a.call(ctx, "database")
	if err != nil || len(f["pg_dump"]) == 0 { // nothing was asked
		return nil, err
	}
	return databaseNotes(f.one("database"), f.one("pg_dump")), nil
}

// Standing is what decides whether a restart is needed, and whether it would do harm.
type Standing struct {
	Live       string // the version, or ""
	Due        bool   // the settings have changed since the last good start
	WebDiffers bool   // the web server has another PORT or PROXY_SECRET than .env
	Scripts    string // compare with server.Scripts
	CanStop    bool   // the scripts know how to stop the app, also if they are not those of this null
	Stopped    bool   // by a person: nothing starts the app but a restart, a deploy or a rollback
}

// Standing asks for it.
func (a *Account) Standing(ctx context.Context) (Standing, error) {
	f, err := a.call(ctx, "list")
	return Standing{Live: f.one("live"), Due: f.one("live") != "" && f.yes("restart_due"), WebDiffers: f.one("web") == "differs", Scripts: f.one("scripts"),
		CanStop: f.yes("can_stop"), Stopped: f.yes("stopped")}, err
}

// Restart starts the live version again without a break, also one that a person has stopped. If it does not work with its
// settings on trial, the one that runs goes on, and the error says why. In it is a *remote.Failed with
// the exit code of remote.sh: 2 is refused, such as when the web server has other settings
// than .env, and 3 is that nothing runs.
func (a *Account) Restart(ctx context.Context) error {
	_, err := a.call(ctx, "restart")
	return err
}

// Stop stops the app until a person starts it again. What it does just now gets up to 20
// seconds to finish.
func (a *Account) Stop(ctx context.Context) error {
	_, err := a.call(ctx, "stop")
	return err
}

// EnvLine writes a setting so that the app reads exactly this value. The errors do not have
// the value.
func EnvLine(name, value string) (string, error) {
	switch {
	case !settingName.MatchString(name):
		return "", fmt.Errorf("%q is not the name of a setting", name)
	case value == "":
		return "", fmt.Errorf("the value of %s is empty; to remove it: null env remove %s", name, name)
	case strings.ContainsAny(value, "\n\r"):
		return "", fmt.Errorf("the value of %s has more than one line, which .env cannot hold", name)
	case strings.ContainsFunc(value, unicode.IsControl):
		return "", fmt.Errorf("the value of %s has a control character, such as a tab: was it copied correctly?", name)
	}
	// The app drops spaces around a value, and one pair of quotes. A second pair around it
	// keeps both.
	first, last := value[0], value[len(value)-1]
	if strings.TrimSpace(value) != value || first == last && (first == '"' || first == '\'') {
		value = `"` + value + `"`
	}
	return name + "=" + value, nil
}

// number reads a number of the server, or 0.
func number(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
