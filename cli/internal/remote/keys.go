package remote

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zf201/nullstack/cli/internal/server"
)

// Keys is the folder of this person for one project on one server: the two keys, and the
// key of the server that the person confirmed.
type Keys struct{ Folder string }

var unusual = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// KeysFor returns the folder for a project, by the path of its Go module, so that a second
// clone of it uses the same keys. It makes nothing.
func KeysFor(module string, t Target) (Keys, error) {
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		home, err := os.UserHomeDir()
		if err != nil {
			return Keys{}, err
		}
		config = filepath.Join(home, ".config")
	}
	if strings.ContainsAny(config, "\"' \t\\%$~") {
		return Keys{}, fmt.Errorf("ssh cannot use keys in %q, because of a character in this path: set XDG_CONFIG_HOME to another folder", config)
	}
	id := sha256.Sum256(fmt.Appendf(nil, "%s\n%s@%s:%d", module, t.User, t.Host, t.Port))
	name := unusual.ReplaceAllString(module[strings.LastIndex(module, "/")+1:], "-")
	return Keys{filepath.Join(config, "nullstack", fmt.Sprintf("%s-%x", name, id[:6]))}, nil
}

// File is the private key for a mode.
func (k Keys) File(mode server.Mode) string { return filepath.Join(k.Folder, string(mode)) }

// KnownHosts holds the key of the server.
func (k Keys) KnownHosts() string { return filepath.Join(k.Folder, "known_hosts") }

// Knows reports whether a person has confirmed the key of the server.
func (k Keys) Knows() bool { return isFile(k.KnownHosts()) }

// Public returns the public part of a key, or "" if there is no such key.
func (k Keys) Public(mode server.Mode) string {
	content, err := os.ReadFile(k.File(mode) + ".pub")
	if err != nil || !isFile(k.File(mode)) {
		return ""
	}
	return strings.TrimSpace(string(content))
}

func isFile(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Mode().IsRegular()
}

// Remember saves the key of the server, which a person has confirmed.
func (k Keys) Remember(h HostKey) error {
	if err := os.MkdirAll(k.Folder, 0o700); err != nil {
		return err
	}
	return writeFile(k.KnownHosts(), h.line, 0o600)
}

// ErrNoPassphrase says that a person left the passphrase of the deploy key empty.
var ErrNoPassphrase = errors.New("the deploy key needs a passphrase: without one, every program on this computer could deploy")

// Make makes the key for a mode. For the deploy key ssh-keygen itself asks the person for a
// passphrase, so null never knows it. Nothing is left of a key without one, unless it is
// open: then it has none on purpose, and a program can use it.
func (k Keys) Make(ctx context.Context, mode server.Mode, project string, open bool, terminal *Terminal) error {
	if err := os.MkdirAll(k.Folder, 0o700); err != nil {
		return err
	}
	// In a folder of its own, so that a key is either complete or not there.
	work, err := os.MkdirTemp(k.Folder, "new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	file := filepath.Join(work, "key")
	// The comment is what tells the keys of a team apart in authorized_keys on the server.
	args := []string{"-q", "-t", "ed25519", "-f", file, "-C", "null-" + string(mode) + " " + project + " " + whoami()}
	asks := mode == server.Deploy && !open
	if !asks {
		args = append(args, "-N", "")
	}
	cmd := exec.CommandContext(ctx, "ssh-keygen", args...)
	cmd.Env = withoutAskpass()
	if asks {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = terminal.file, terminal.file, terminal.file
		err = cmd.Run()
	} else {
		var out []byte
		if out, err = cmd.CombinedOutput(); err != nil {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("ssh-keygen made no key: %w", err)
	}
	if asks && isOpen(ctx, file) {
		return ErrNoPassphrase
	}
	// The private part last: without it the key counts as missing.
	return errors.Join(os.Rename(file+".pub", k.File(mode)+".pub"), os.Rename(file, k.File(mode)))
}

// Open reports whether the key for a mode has no passphrase.
func (k Keys) Open(ctx context.Context, mode server.Mode) bool { return isOpen(ctx, k.File(mode)) }

func isOpen(ctx context.Context, file string) bool {
	return exec.CommandContext(ctx, "ssh-keygen", "-y", "-P", "", "-f", file).Run() == nil
}

// withoutAskpass is the environment without a program that could answer in place of the
// person.
func withoutAskpass() (env []string) {
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "SSH_ASKPASS") {
			env = append(env, v)
		}
	}
	return env
}

func whoami() string {
	name, computer := "somebody", "somewhere"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	if h, err := os.Hostname(); err == nil {
		computer = h
	}
	return unusual.ReplaceAllString(name, "-") + "@" + unusual.ReplaceAllString(computer, "-")
}

// HostKey is the key with which a server proves who it is.
type HostKey struct {
	Kind        string // such as ED25519
	Fingerprint string // such as SHA256:…
	line        []byte // for known_hosts
}

// AskHostKey connects without logging in, and returns the key that the server shows. The
// server has proven that it holds the key, but not that it is the right server: only a
// person can tell.
func AskHostKey(ctx context.Context, t Target) (key HostKey, err error) {
	work, err := os.MkdirTemp("", "null-host-")
	if err != nil {
		return key, err
	}
	defer os.RemoveAll(work)
	file := filepath.Join(work, "known_hosts")
	args := append(config(), common(file)...)
	args = append(args, "-S", "none", "-o", "ControlMaster=no", "-o", "StrictHostKeyChecking=accept-new", "-o", "HashKnownHosts=no",
		"-o", "BatchMode=yes", "-o", "PreferredAuthentications=none")
	out, err := exec.CommandContext(ctx, "ssh", append(append(args, destination(t.User, t.Host, t.Port)...), "true")...).CombinedOutput()
	if ctx.Err() != nil {
		return key, ctx.Err()
	}
	// ssh fails, as it may not log in. What counts is whether it has seen a key.
	line, readErr := os.ReadFile(file)
	if readErr != nil || len(line) == 0 {
		if err == nil {
			err = readErr
		}
		if text := strings.TrimSpace(Printable(string(out))); text != "" {
			err = &Lost{Said: text}
		}
		return key, err
	}
	shown, err := exec.CommandContext(ctx, "ssh-keygen", "-l", "-f", file).Output()
	fields := strings.Fields(string(shown)) // 256 SHA256:… nullstack (ED25519)
	if err != nil || len(fields) < 4 {
		return key, fmt.Errorf("ssh-keygen does not understand the key of the server: %w", said(err))
	}
	return HostKey{Kind: strings.Trim(fields[len(fields)-1], "()"), Fingerprint: fields[1], line: line}, nil
}

// TryKnownHosts writes the key of the server to a file that is only for this call of null.
func (h HostKey) TryKnownHosts(folder string) (file string, err error) {
	file = filepath.Join(folder, "known_hosts")
	return file, os.WriteFile(file, h.line, 0o600)
}
