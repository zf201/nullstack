// Package remote reaches the server of a project: where it is (deploy.json), the keys for
// it, ssh, and the person at the terminal who has to agree to changes.
package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// TargetFile is the file in the folder of a project that says where its server is. It is
// different for each team, so git ignores it. It holds no secrets.
const TargetFile = "deploy.json"

// Target is the content of TargetFile.
type Target struct {
	Address string `json:"address"` // of the app, such as https://shop.example.com
	Host    string `json:"host"`    // for ssh; may be a name from the person's ssh config
	// HostName is the real name of Host, if the ssh config says that it has another one. The
	// keys of null do not use that config.
	HostName  string `json:"hostName,omitempty"`
	User      string `json:"user"`
	Port      int    `json:"port"`
	Folder    string `json:"folder"`       // of the app, outside the web folder
	WebFolder string `json:"webFolder"`    // what the web server shows at the address
	Arch      string `json:"architecture"` // as Go calls it: amd64 or arm64
}

// ErrNoTarget says that the project has no server yet.
var ErrNoTarget = errors.New("this project has no server yet: null setup prepares one")

// LoadTarget reads and checks the file. A missing one is ErrNoTarget.
func LoadTarget(root string) (t Target, err error) {
	content, err := os.ReadFile(filepath.Join(root, TargetFile))
	if errors.Is(err, fs.ErrNotExist) {
		return t, ErrNoTarget
	}
	if err != nil {
		return t, err
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields() // most likely a typing mistake
	if err := decoder.Decode(&t); err != nil {
		return t, fmt.Errorf("%s: %w", TargetFile, err)
	}
	if err := t.Check(); err != nil {
		return t, fmt.Errorf("%s: %w", TargetFile, err)
	}
	return t, nil
}

// Save writes the file at once, so that it is never half there.
func (t Target) Save(root string) error {
	if err := t.Check(); err != nil {
		return err
	}
	return writeFile(filepath.Join(root, TargetFile), t.content(), 0o644)
}

// Saved reports whether the file has exactly these values.
func (t Target) Saved(root string) bool {
	content, err := os.ReadFile(filepath.Join(root, TargetFile))
	return err == nil && bytes.Equal(content, t.content())
}

func (t Target) content() []byte {
	content, _ := json.MarshalIndent(t, "", "  ") // strings and a number: cannot fail
	return append(content, '\n')
}

// Check refuses what ssh or the server could take for something else, such as a host that
// begins with a dash.
func (t Target) Check() error {
	for _, err := range []error{checkAddress(t.Address), CheckHost(t.Host), CheckUser(t.User), checkPort(t.Port),
		checkFolder("folder", t.Folder), checkFolder("webFolder", t.WebFolder)} {
		if err != nil {
			return err
		}
	}
	if t.HostName != "" {
		if err := CheckHost(t.HostName); err != nil {
			return err
		}
	}
	if t.Arch != "amd64" && t.Arch != "arm64" {
		return fmt.Errorf("the architecture must be amd64 or arm64, not %q", t.Arch)
	}
	return nil
}

var (
	hostForm = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?|[0-9A-Fa-f:]*:[0-9A-Fa-f:.]+)$`)
	userForm = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._@+-]{0,63}$`)
)

// CheckHost checks the name or the address of a server.
func CheckHost(s string) error {
	if !hostForm.MatchString(s) {
		return fmt.Errorf("%q is not the name of a server, such as server.example.com", s)
	}
	return nil
}

// CheckUser checks the name of an account.
func CheckUser(s string) error {
	if !userForm.MatchString(s) {
		return fmt.Errorf("%q is not the name of a user", s)
	}
	return nil
}

func checkPort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("the port of ssh must be between 1 and 65535, not %d", port)
	}
	return nil
}

func checkFolder(name, s string) error {
	if !path.IsAbs(s) || path.Clean(s) != s || s == "/" || strings.ContainsFunc(s, invisible) {
		return fmt.Errorf("%s must be a complete path on the server, not %q", name, s)
	}
	return nil
}

// invisible letters can make a path look like another one.
func invisible(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func checkAddress(s string) error {
	if clean, err := ParseAddress(s); err != nil {
		return err
	} else if clean != s {
		return fmt.Errorf("the address must be written as %s", clean)
	}
	return nil
}

// ParseAddress takes what a person types as the address of the app: https:// may be missing.
func ParseAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" ||
		u.RawQuery != "" || u.Fragment != "" || CheckHost(u.Hostname()) != nil {
		return "", errors.New("this must be an https address without a path, such as https://shop.example.com")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

// writeFile writes a file beside the old one and moves it into place.
func writeFile(file string, content []byte, mode os.FileMode) error {
	next, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(next.Name())
	_, err = next.Write(content)
	if err := errors.Join(err, next.Chmod(mode), next.Close()); err != nil {
		return err
	}
	return os.Rename(next.Name(), file)
}

// Printable returns text from the server without what could control a terminal.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}
