// Package server holds what null puts on a hosting account: the script that answers the
// keys of null, the one that keeps the app running, and what connects the web server to
// the app. It fills in what differs per account.
//
// To replace a script on a server, write a new file and move it into place: the old one
// may be running.
package server

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	// RemoteSh is remote.sh, for the folder of the app. It finds everything from there.
	//go:embed remote.sh
	RemoteSh string
	// RunSh is run.sh, for the folder of the app.
	//go:embed run.sh
	RunSh string

	//go:embed start.php
	startPHP string
	//go:embed htaccess
	htaccess string
)

var toolsLine = regexp.MustCompile(`(?m)^TOOLS='([a-z0-9 ]+)'$`)

// Tools returns the programs that the scripts need on the server, sorted. bash comes on top.
func Tools() []string {
	tools := []string{"bash"}
	for _, script := range []string{RemoteSh, RunSh} {
		tools = append(tools, strings.Fields(toolsLine.FindStringSubmatch(script)[1])...)
	}
	slices.Sort(tools)
	return slices.Compact(tools)
}

// Scripts is a short hash of both scripts, as remote.sh gives its own in status.
func Scripts() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(RemoteSh+RunSh)))[:12] }

// Mode is what a key may do.
type Mode string

const (
	Read   Mode = "read"   // status, logs and pending migrations
	Deploy Mode = "deploy" // everything
)

// The first and the last line of the part of .htaccess that belongs to null.
const (
	HtaccessBegin = "# BEGIN nullstack"
	HtaccessEnd   = "# END nullstack"
)

// HtaccessTemplate returns the part of .htaccess with @PORT@ and @SECRET@ in it. null setup
// lets the server fill them in, because the secret never leaves it.
func HtaccessTemplate() string { return htaccess }

// StartPHP returns start.php for the web folder. base is the folder of the app.
func StartPHP(base string) (string, error) {
	if err := checkBase(base); err != nil {
		return "", err
	}
	php := func(s string) string {
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
	}
	// Quoted for the shell and then for PHP. PHP's own escapeshellarg drops letters like
	// č in some locales.
	return strings.NewReplacer("@RUN@", php(ShellQuote(base+"/run.sh")), "@LOCK@", php(base+"/start.lock"), "@STOPPED@", php(base+"/stopped")).Replace(startPHP), nil
}

// secrets are the characters without a meaning in .htaccess, where $ and % have one that
// not every web server lets us escape. Those of base64 are among them.
var secrets = regexp.MustCompile(`^[A-Za-z0-9+/=_-]{32,200}$`)

// Htaccess returns the part of .htaccess that sends all requests to the app. The errors
// never contain the secret.
func Htaccess(port int, secret string) (string, error) {
	if port < 1024 || port > 65535 {
		return "", fmt.Errorf("port %d is not between 1024 and 65535", port)
	}
	if !secrets.MatchString(secret) {
		return "", errors.New("PROXY_SECRET must have 32 to 200 characters, only letters, digits and + / = _ -")
	}
	return strings.NewReplacer("@PORT@", strconv.Itoa(port), "@SECRET@", secret).Replace(htaccess), nil
}

// Crontab returns the lines that start the app after a restart of the server, and if
// nothing else did. Every 30 minutes and not more often: the terms of some hosts allow
// no more, and run.sh and start.php are quicker anyway.
func Crontab(base string) (string, error) {
	if err := checkBase(base); err != nil {
		return "", err
	}
	// cron ends a command at a %, also inside quotes.
	run := "bash " + strings.ReplaceAll(ShellQuote(base+"/run.sh"), "%", `\%`) + " > /dev/null 2>&1"
	return "@reboot " + run + "\n*/30 * * * * " + run + "\n", nil
}

// keyType is the start of a line with a public key. Options, which could allow more, come
// before it, so a line with them does not match.
var keyType = regexp.MustCompile(`^(ssh-(ed25519|rsa)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com)$`)

// AuthorizedKey returns the line for authorized_keys that limits a public key, the
// content of a .pub file, to the commands of a mode.
func AuthorizedKey(base string, mode Mode, publicKey string) (string, error) {
	if err := checkBase(base); err != nil {
		return "", err
	}
	if mode != Read && mode != Deploy {
		return "", fmt.Errorf("unknown mode %q", mode)
	}
	publicKey = strings.TrimSpace(publicKey)
	parts := strings.SplitN(publicKey, " ", 3)
	if len(parts) < 2 || !keyType.MatchString(parts[0]) || !oneLine(publicKey) {
		return "", errors.New("this is not one public key")
	}
	if _, err := base64.StdEncoding.DecodeString(parts[1]); err != nil {
		return "", errors.New("this is not a valid public key")
	}
	command := strings.ReplaceAll(ShellQuote(base+"/remote.sh")+" "+string(mode), `"`, `\"`)
	// restrict: no terminal, no forwarding of ports, agent or X11, no ~/.ssh/rc.
	return `restrict,command="bash ` + command + `" ` + publicKey + "\n", nil
}

// checkBase refuses folders that cannot be written safely in all the places where they
// are needed. Spaces, quotes, $ and % are fine.
func checkBase(base string) error {
	if !path.IsAbs(base) || path.Clean(base) != base || base == "/" {
		return fmt.Errorf("the folder of the app %q must be a complete path, without . or .. or a / at the end", base)
	}
	if !oneLine(base) || strings.Contains(base, `\`) {
		return fmt.Errorf("the folder of the app %q must not have a backslash or control characters", base)
	}
	return nil
}

func oneLine(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// StartPHPCall returns the text in start.php that starts the app in the folder base, by which
// null setup knows the file as its own.
func StartPHPCall(base string) (string, error) {
	page, err := StartPHP(base)
	_, call, _ := strings.Cut(page, "exec('bash ' . ")
	call, _, _ = strings.Cut(call, " . ' > /dev/null")
	return call, err
}

// ShellQuote makes one word for a shell.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
