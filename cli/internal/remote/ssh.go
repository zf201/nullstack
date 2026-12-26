package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/server"
)

// ConfigFile takes the place of the person's ssh config. Only tests set it: ssh finds that
// file through the account and not through HOME, so they could not keep away from it.
var ConfigFile string

// alias is the name of the server in the known_hosts file of null. It is always the same,
// because that file is for one server only, whatever name or port leads there.
const alias = "nullstack"

// common are the options of every call. Nothing of the person's ssh config can open a way
// from the server to this computer, and only the key that a person confirmed counts.
func common(knownHosts string) []string {
	return []string{"-T",
		"-o", "ForwardAgent=no", "-o", "ForwardX11=no", "-o", "ClearAllForwardings=yes",
		"-o", "PermitLocalCommand=no", "-o", "RemoteCommand=none", "-o", "RequestTTY=no",
		"-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4",
		"-o", "HostKeyAlias=" + alias, "-o", "CheckHostIP=no", "-o", "UpdateHostKeys=no",
		"-o", "UserKnownHostsFile=" + knownHosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR"}
}

// config is the ssh config of the person, which only their normal access uses.
func config() []string {
	if ConfigFile == "" {
		return nil
	}
	return []string{"-F", ConfigFile}
}

func destination(user, host string, port int) []string {
	return []string{"-p", strconv.Itoa(port), "-l", user, "--", host}
}

// Resolve asks ssh what the person's config says about a host. It connects to nothing.
func Resolve(ctx context.Context, host string) (hostName, user string, port int, err error) {
	if err := CheckHost(host); err != nil {
		return "", "", 0, err
	}
	out, err := exec.CommandContext(ctx, "ssh", append(config(), "-G", "--", host)...).Output()
	if err != nil {
		return "", "", 0, fmt.Errorf("ssh does not understand its config: %w", said(err))
	}
	hostName, port = host, 22
	for line := range strings.Lines(string(out)) {
		switch name, value, _ := strings.Cut(strings.TrimSpace(line), " "); name {
		case "hostname":
			hostName = value
		case "user":
			user = value
		case "port":
			if n, err := strconv.Atoi(value); err == nil {
				port = n
			}
		}
	}
	return hostName, user, port, nil
}

func said(err error) error {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && len(exit.Stderr) > 0 {
		return errors.New(strings.TrimSpace(Printable(string(exit.Stderr))))
	}
	return err
}

// Connection is a way to the server. Open makes several commands share one login, so that
// a person types a password or a passphrase only once.
type Connection struct {
	options []string // without the shared login
	dest    []string
	person  bool   // only a person may give the passphrase, not a program in SSH_ASKPASS
	socket  string // of the shared login, or empty
	folder  string // that holds the socket
}

// Normal is the access that the person has anyway, with their own ssh config, keys, agent
// or password. Setup needs it, because the keys of null do not exist yet, and may not
// change settings later.
func Normal(t Target, knownHosts string) *Connection {
	return &Connection{options: append(config(), common(knownHosts)...), dest: destination(t.User, t.Host, t.Port)}
}

// WithKey is the access with one of the keys of null. Nothing else of this person is
// offered to the server, and no config is read.
func WithKey(t Target, keys Keys, mode server.Mode) *Connection {
	name := t.HostName
	if name == "" {
		name = t.Host
	}
	options := append([]string{"-F", "/dev/null", "-i", keys.File(mode), "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
		"-o", "PreferredAuthentications=publickey"}, common(keys.KnownHosts())...)
	return &Connection{options: options, dest: destination(t.User, name, t.Port), person: mode == server.Deploy}
}

// Open logs in, and keeps that login for the commands that follow. ssh itself asks for a
// password or a passphrase, at the terminal; without a terminal it does not ask. Close has
// to be called. If this program is killed, ssh ends the login after idle.
func (c *Connection) Open(ctx context.Context, terminal bool, idle time.Duration) error {
	// The path of a socket has little more than 100 bytes, and ssh adds some to it.
	parent := os.TempDir()
	if len(parent) > 60 {
		parent = "/tmp"
	}
	folder, err := os.MkdirTemp(parent, "null-")
	if err != nil {
		return err
	}
	socket := filepath.Join(folder, "s")
	args := append([]string{"-f", "-N", "-S", socket, "-o", "ControlMaster=yes", "-o", "ControlPersist=" + strconv.Itoa(int(idle.Seconds())),
		"-o", "StrictHostKeyChecking=yes", "-o", "BatchMode=" + yes(!terminal)}, c.options...)
	// A file and not a pipe: the login stays in the background and would keep a pipe open.
	stderr, err := os.Create(filepath.Join(folder, "stderr"))
	if err != nil {
		os.RemoveAll(folder)
		return err
	}
	defer stderr.Close()
	cmd := exec.CommandContext(ctx, "ssh", append(args, c.dest...)...)
	cmd.Stderr = stderr
	if c.person {
		cmd.Env = append(withoutAskpass(), "SSH_ASKPASS_REQUIRE=never")
	}
	err = cmd.Run()
	if err == nil {
		_, err = os.Stat(socket)
	}
	if err != nil {
		text, _ := os.ReadFile(stderr.Name())
		os.RemoveAll(folder)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Lost{Said: strings.TrimSpace(Printable(string(text)))}
	}
	c.socket, c.folder = socket, folder
	return nil
}

func yes(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// IsOpen reports whether the shared login is still there. Without it, each command of a key
// that has no passphrase logs in for itself.
func (c *Connection) IsOpen() bool {
	_, err := os.Stat(c.socket)
	return c.socket != "" && err == nil
}

// Close ends the shared login.
func (c *Connection) Close() {
	if c.socket == "" {
		return
	}
	// Not the context of the caller, which may be over already.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "ssh", "-F", "/dev/null", "-S", c.socket, "-O", "exit", "--", alias).Run()
	os.RemoveAll(c.folder)
	c.socket, c.folder = "", ""
}

// Run runs a command on the server. The command line can be seen by everybody there, so it
// must never contain the value of a setting: those go through stdin. The error is *Lost if
// ssh failed, and *Failed if the command did.
func (c *Connection) Run(ctx context.Context, stdin io.Reader, stdout io.Writer, command string) error {
	_, err := c.run(ctx, stdin, stdout, command)
	return err
}

// Ask is Run for a command that says something also if it succeeds: said is its standard
// error, printable. out is as the server sent it.
func (c *Connection) Ask(ctx context.Context, stdin io.Reader, command string) (out, said string, err error) {
	var stdout strings.Builder
	said, err = c.run(ctx, stdin, &stdout, command)
	return stdout.String(), said, err
}

func (c *Connection) run(ctx context.Context, stdin io.Reader, stdout io.Writer, command string) (said string, err error) {
	args := []string{"-o", "StrictHostKeyChecking=yes", "-o", "BatchMode=yes", "-o", "ControlMaster=no"}
	if c.socket != "" {
		args = append(args, "-S", c.socket)
	} else {
		args = append(args, "-S", "none")
	}
	args = append(append(append(args, c.options...), c.dest...), command)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	var stderr strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	text := strings.TrimSpace(Printable(stderr.String()))
	exit, isExit := errors.AsType[*exec.ExitError](err)
	switch {
	case err == nil:
		return text, nil
	case ctx.Err() != nil:
		return text, ctx.Err()
	case isExit && exit.ExitCode() == 255:
		return text, &Lost{Said: text}
	case isExit:
		return text, &Failed{Code: exit.ExitCode(), Said: text}
	}
	return text, err
}

// Failed says that a command on the server ended with an error.
type Failed struct {
	Code int
	Said string // its standard error, printable
}

func (e *Failed) Error() string {
	if e.Said == "" {
		return fmt.Sprintf("the server ended with exit code %d", e.Code)
	}
	return e.Said
}

// Lost says that ssh could not log in, or lost the connection.
type Lost struct{ Said string }

func (e *Lost) Error() string {
	switch {
	case strings.Contains(e.Said, "Host key verification failed"):
		return "the server shows another key than the one you confirmed"
	case e.Said == "":
		return "the connection to the server was lost"
	}
	return "ssh says: " + e.Said
}

// Unlimited reports whether a key gets past the script to which it is limited: if the server
// lets whoever logs in set BASH_ENV, bash runs the text in it before the script. SHLVL goes
// with it, because some builds of bash ignore BASH_ENV in the first shell of a login. It
// uses a login of its own, as a shared one passes on no variables.
func (c *Connection) Unlimited(ctx context.Context) (bool, error) {
	const said = "null-got-past-the-script"
	args := []string{"-o", "StrictHostKeyChecking=yes", "-o", "BatchMode=yes", "-S", "none", "-o", "ControlMaster=no", "-o", "SendEnv=BASH_ENV SHLVL"}
	cmd := exec.CommandContext(ctx, "ssh", append(append(append(args, c.options...), c.dest...), "status")...)
	cmd.Env = append(os.Environ(), "BASH_ENV=$(echo "+said+" >&2)", "SHLVL=5")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 255 {
		return false, &Lost{Said: strings.TrimSpace(Printable(string(out)))}
	}
	return strings.Contains(string(out), said), nil
}
