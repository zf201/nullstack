// Package servertest runs a server like a hosting account in a container on this
// computer, for tests of everything that null does over ssh.
package servertest

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	image = "nullstack-test-server"
	// User owns the account.
	User = "site"
	// Home is the folder of the account, and WebFolder what the web server shows.
	Home      = "/home/site"
	WebFolder = Home + "/public_html"
)

// Server is a running container.
type Server struct {
	Name         string // of the container
	SSHPort      string // on 127.0.0.1
	HTTPURL, URL string // the site without and with https
	KnownHosts   string // the file with the key of the server
	Client       *http.Client
	t            testing.TB
	keys         string // folder
}

// built makes the image once for all tests of a package. It stays, so that the next run is
// fast; Docker builds it again when the Dockerfile changes.
var built = sync.OnceValues(func() (string, error) {
	_, file, _, _ := runtime.Caller(0)
	out, err := exec.Command("docker", "build", "-q", "-t", image, filepath.Join(filepath.Dir(file), "..", "testdata")).CombinedOutput()
	return string(out), err
})

// Start runs a new server, which the end of the test removes. Without Docker the test is
// skipped, but not on CI, where Linux has it. args are more options for docker run.
func Start(t testing.TB, args ...string) *Server {
	t.Helper()
	if out, err := exec.Command("docker", "version", "--format", "{{.Server.Os}}").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "linux" {
		if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
			t.Fatalf("these tests need Docker: %v\n%s", err, out)
		}
		t.Skip("needs Docker, which does not run here")
	}
	if out, err := built(); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	id := make([]byte, 6)
	rand.Read(id)
	s := &Server{Name: image + "-" + hex.EncodeToString(id), t: t, keys: t.TempDir()}
	run := []string{"run", "-d", "--init", "--name", s.Name, "-p", "127.0.0.1::22", "-p", "127.0.0.1::80", "-p", "127.0.0.1::443"}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", s.Name).Run() })
	command(t, nil, "docker", append(append(run, args...), image)...)

	port := func(inside string) string {
		_, port, err := net.SplitHostPort(strings.TrimSpace(command(t, nil, "docker", "port", s.Name, inside)))
		if err != nil {
			t.Fatal(err)
		}
		return port
	}
	s.SSHPort = port("22")
	s.HTTPURL, s.URL = "http://127.0.0.1:"+port("80"), "https://127.0.0.1:"+port("443")
	s.Client = &http.Client{
		Timeout:       20 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, MaxIdleConnsPerHost: 10}, // a certificate made in the image
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		res, err := s.Client.Get(s.URL)
		if err == nil {
			res.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the test server does not start: %v\n%s", err, command(t, nil, "docker", "logs", s.Name))
		}
	}
	s.KnownHosts = filepath.Join(s.keys, "known_hosts")
	host := "[127.0.0.1]:" + s.SSHPort + " " + command(t, nil, "docker", "exec", s.Name, "cat", "/etc/ssh/ssh_host_ed25519_key.pub")
	if err := os.WriteFile(s.KnownHosts, []byte(host), 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

// Shell runs a script as the owner of the account, past ssh, and returns its output.
func (s *Server) Shell(script string, args ...string) string {
	s.t.Helper()
	return command(s.t, nil, "docker", append([]string{"exec", "-u", User, "-w", Home, s.Name, "bash", "-c", script, "bash"}, args...)...)
}

// Root runs a script as root, which nobody can on a real account.
func (s *Server) Root(script string) string {
	s.t.Helper()
	return command(s.t, nil, "docker", "exec", s.Name, "bash", "-c", script)
}

// Write puts a file into the account.
func (s *Server) Write(file, content, mode string) {
	s.t.Helper()
	command(s.t, []byte(content), "docker", "exec", "-i", "-u", User, s.Name, "bash", "-c", `cat > "$1" && chmod "$2" "$1"`, "bash", file, mode)
}

// NewKey makes a key and returns its file; the public part is beside it, with .pub.
func (s *Server) NewKey(name string) string {
	s.t.Helper()
	file := filepath.Join(s.keys, name)
	command(s.t, nil, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", name, "-f", file)
	return file
}

// SSH returns the arguments of ssh for one of the keys, up to the host. Nothing of the
// person at this computer is read or used.
func (s *Server) SSH(key string, options ...string) []string {
	args := []string{"-F", "/dev/null", "-p", s.SSHPort, "-i", key, "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
		"-o", "UserKnownHostsFile=" + s.KnownHosts, "-o", "GlobalKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=yes",
		"-o", "BatchMode=yes", "-o", "LogLevel=ERROR"}
	return append(append(args, options...), User+"@127.0.0.1")
}

func command(t testing.TB, stdin []byte, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s%s", name, strings.Join(args, " "), err, out, stderr.String())
	}
	return string(out)
}
