package server

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const (
	testSecret = "kX3-_+/=kX3-_+/=kX3-_+/=kX3-_+/="
	testKey    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKHEChTPlWbXrFkVHIyqqbMbxQjQvKsTPdsFFvkcuZ0k ana@laptop"
	// oddBase has every character that means something to a shell, PHP, cron or ssh.
	oddBase = `/home/site/it's "my" 100% $HOME & ; #čž,app`
)

func TestFilledIn(t *testing.T) {
	block, err := Htaccess(39187, testSecret)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(block, HtaccessBegin+"\n") || !strings.HasSuffix(block, "\n"+HtaccessEnd+"\n") {
		t.Errorf("the block is not between its markers:\n%s", block)
	}
	for _, want := range []string{"http://127.0.0.1:39187/$1 [P,L]", `set X-Proxy-Secret "` + testSecret + `"`} {
		if !strings.Contains(block, want) {
			t.Errorf("no %s in\n%s", want, block)
		}
	}
	key, err := AuthorizedKey("/home/site/app", Read, testKey+"\n")
	if want := `restrict,command="bash '/home/site/app/remote.sh' read" ` + testKey + "\n"; key != want || err != nil {
		t.Errorf("AuthorizedKey = %q, %v; want %q", key, err, want)
	}
	cron, err := Crontab("/home/site/50%")
	if want := `*/30 * * * * bash '/home/site/50\%/run.sh' > /dev/null 2>&1` + "\n"; !strings.HasSuffix(cron, "\n"+want) || err != nil {
		t.Errorf("Crontab = %q, %v; want the line %q", cron, err, want)
	}
	page, err := StartPHP(oddBase)
	if err != nil || strings.Contains(page, "@RUN@") {
		t.Errorf("StartPHP = %v\n%s", err, page)
	}
}

func TestTools(t *testing.T) {
	tools := Tools()
	for _, want := range []string{"bash", "curl", "flock", "pgrep", "setsid"} {
		if !slices.Contains(tools, want) {
			t.Errorf("Tools() = %q, without %s", tools, want)
		}
	}
}

func TestRefusedValues(t *testing.T) {
	for _, base := range []string{"", "/", "app", "/home/site/", "/home/../etc", "/home/a\nb", "/home/a\x00b", `/home/a\b`, "/home/a\xff"} {
		if _, err := StartPHP(base); err == nil {
			t.Errorf("StartPHP accepts %q", base)
		}
		if _, err := Crontab(base); err == nil {
			t.Errorf("Crontab accepts %q", base)
		}
		if _, err := AuthorizedKey(base, Read, testKey); err == nil {
			t.Errorf("AuthorizedKey accepts %q", base)
		}
	}
	for _, secret := range []string{"", "short", testSecret + `"`, testSecret + "\nRewriteEngine Off", testSecret + "%{HTTPS}e", testSecret + "${PATH}", testSecret + `\`, testSecret + " x"} {
		if _, err := Htaccess(39187, secret); err == nil || secret != "" && strings.Contains(err.Error(), secret) {
			t.Errorf("Htaccess with the secret %q: %v", secret, err)
		}
	}
	for _, port := range []int{-1, 0, 80, 65536} {
		if _, err := Htaccess(port, testSecret); err == nil {
			t.Errorf("Htaccess accepts port %d", port)
		}
	}
	for _, key := range []string{"", "ssh-ed25519", "ssh-ed25519 not*base64", testKey + "\n" + testKey, `command="sh" ` + testKey, "-----BEGIN OPENSSH PRIVATE KEY-----"} {
		if _, err := AuthorizedKey("/home/site/app", Deploy, key); err == nil {
			t.Errorf("AuthorizedKey accepts the key %q", key)
		}
	}
	if _, err := AuthorizedKey("/home/site/app", `read" x`, testKey); err == nil {
		t.Error("AuthorizedKey accepts an unknown mode")
	}
}

func TestShellcheck(t *testing.T) {
	if _, err := exec.LookPath("shellcheck"); err != nil {
		t.Skip("needs shellcheck; CI runs it in any case")
	}
	if out, err := exec.Command("shellcheck", "remote.sh", "run.sh").CombinedOutput(); err != nil {
		t.Errorf("shellcheck: %v\n%s", err, out)
	}
}
