package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/ptytest"
	"github.com/zf201/nullstack/cli/internal/server"
)

// TestMain also stands in for null, so that it can ask at a terminal of its own.
func TestMain(m *testing.M) {
	ConfigFile = os.DevNull
	if os.Getenv("ASK") == "" {
		os.Exit(m.Run())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	terminal, err := OpenTerminal()
	if err != nil {
		fmt.Println(err)
		return
	}
	switch os.Getenv("ASK") {
	case "yes":
		fmt.Println("busy")
		time.Sleep(time.Second)
		yes, err := terminal.Yes(ctx, "Sure?")
		fmt.Println("answer", yes, err)
	case "word":
		fmt.Println("busy")
		time.Sleep(time.Second)
		same, err := terminal.Word(ctx, "Type shop", "shop")
		fmt.Println("answer", same, err)
	case "hidden":
		text, err := terminal.Hidden(ctx, "Value")
		fmt.Printf("answer %d %v\n", len(text), err)
		line, err := terminal.Ask(ctx, "Name", "ana")
		fmt.Println("then", line, err)
	}
}

func asking(t *testing.T, what string) *ptytest.Session {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "ASK="+what)
	return ptytest.Start(t, cmd)
}

func TestTerminal(t *testing.T) {
	// What somebody typed or pasted before the question does not agree to it.
	s := asking(t, "yes")
	s.Expect("busy")
	s.Type("yes")
	s.Answer("Sure? Type yes: ", "")
	s.Expect("answer false")
	s.End()
	for answer, want := range map[string]string{"yes": "true", " YES ": "true", "y": "false", "": "false", "yes please": "false"} {
		s := asking(t, "yes")
		s.Answer("Sure? Type yes: ", answer)
		s.Expect("answer " + want)
		s.End()
	}

	s = asking(t, "word")
	s.Expect("busy")
	s.Type("shop")
	s.Answer("Type shop: ", "")
	s.Expect("answer false")
	s.End()
	for answer, want := range map[string]string{"shop": "true", " shop ": "true", "Shop": "false", "yes": "false"} {
		s := asking(t, "word")
		s.Answer("Type shop: ", answer)
		s.Expect("answer " + want)
		s.End()
	}

	s = asking(t, "hidden")
	s.Answer("Value: ", "hunter2 ")
	s.Expect("answer 8 <nil>")
	s.Answer("Name [ana]: ", "")
	s.Expect("then ana")
	s.End()
	if strings.Contains(s.Output(), "hunter2") {
		t.Errorf("the value is on the screen: %q", s.Output())
	}
	// After Ctrl+C the terminal shows again what is typed.
	s = asking(t, "hidden")
	s.Expect("Value: ")
	s.Press("\x03")
	s.Expect("answer 0 context canceled")
	s.Answer("Name [ana]: ", "")
	s.End()

	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "ASK=yes")
	cmd.SysProcAttr = withoutTerminal
	cmd.Stdin = strings.NewReader("yes\n")
	if out, err := cmd.Output(); err != nil || string(out) != ErrNoTerminal.Error()+"\n" {
		t.Errorf("without a terminal: %q, %v", out, err)
	}
}

var good = Target{Address: "https://shop.example.com", Host: "server.example.com", User: "ana", Port: 22, Folder: "/home/ana/apps/shop", WebFolder: "/home/ana/public_html", Arch: "amd64"}

func TestTarget(t *testing.T) {
	root := t.TempDir()
	if _, err := LoadTarget(root); !errors.Is(err, ErrNoTarget) {
		t.Errorf("err = %v", err)
	}
	if err := good.Save(root); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadTarget(root); err != nil || got != good || !got.Saved(root) {
		t.Errorf("LoadTarget = %+v, %v", got, err)
	}
	for name, change := range map[string]func(*Target){
		"an option as host": func(t *Target) { t.Host = "-oProxyCommand=x" },
		"an option as name": func(t *Target) { t.HostName = "-F" },
		"two words":         func(t *Target) { t.Host = "a b" },
		"an option as user": func(t *Target) { t.User = "-l" },
		"a user with @":     func(t *Target) { t.User = "a b@c" },
		"no port":           func(t *Target) { t.Port = 0 },
		"a relative folder": func(t *Target) { t.Folder = "apps" },
		"a line break":      func(t *Target) { t.WebFolder = "/a\nb" },
		"a path that turns": func(t *Target) { t.WebFolder = "/home/\u202ex" },
		"the whole disk":    func(t *Target) { t.WebFolder = "/" },
		"http":              func(t *Target) { t.Address = "http://shop.example.com" },
		"a path":            func(t *Target) { t.Address = "https://shop.example.com/x" },
		"another processor": func(t *Target) { t.Arch = "386" },
	} {
		bad := good
		change(&bad)
		if bad.Check() == nil || bad.Save(root) == nil {
			t.Errorf("accepts %s", name)
		}
	}
	if err := os.WriteFile(filepath.Join(root, TargetFile), []byte(`{"adress": "https://shop.example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTarget(root); err == nil || !strings.Contains(err.Error(), "adress") {
		t.Errorf("a mistyped name: %v", err)
	}
	for typed, want := range map[string]string{"shop.example.com": good.Address, " HTTPS://Shop.example.com/ ": good.Address, "https://a.example:8443": "https://a.example:8443",
		"http://a.example": "", "a.example/x": "", "": "", "https://u:p@a.example": "", "ftp://a.example": "", "https://a b": ""} {
		if got, err := ParseAddress(typed); got != want || (err == nil) != (want != "") {
			t.Errorf("ParseAddress(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
}

func TestKeys(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	k, err := KeysFor("github.com/ana/shop", good)
	if err != nil || filepath.Dir(k.Folder) != filepath.Join(config, "nullstack") || !strings.HasPrefix(filepath.Base(k.Folder), "shop-") {
		t.Fatalf("KeysFor = %q, %v", k.Folder, err)
	}
	other := good
	other.User = "eva"
	if second, _ := KeysFor("github.com/ana/shop", other); second == k {
		t.Error("two accounts share a folder")
	}
	if k.Public(server.Read) != "" || k.Knows() {
		t.Error("there are keys in an empty folder")
	}
	if err := k.Make(t.Context(), server.Read, "shop", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := server.AuthorizedKey("/home/ana/app", server.Read, k.Public(server.Read)); err != nil {
		t.Errorf("%v: %q", err, k.Public(server.Read))
	}
	for file, want := range map[string]os.FileMode{k.Folder: 0o700, k.File(server.Read): 0o600} {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", file, info.Mode(), err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", "/tmp/${HOME}")
	if _, err := KeysFor("shop", good); err == nil {
		t.Error("accepts a folder that ssh would read differently")
	}
}

func TestPrintable(t *testing.T) {
	if got := Printable("a\x1b[2Jb\r\n\tč\u202e\x00\xff"); got != "a[2Jb\n\tč?" {
		t.Errorf("Printable = %q", got)
	}
}
