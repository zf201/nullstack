package project

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const template = "../../../template"

// The template is what every project begins with, so this also notices when its settings
// get other names.
func TestSettingsOfTheTemplate(t *testing.T) {
	s, err := ReadSettings(template)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Settings{UsesSMTP: true, UsesBackups: true, CacheStore: "postgres", MailFrom: "Nullapp <app@example.com>"}); s != want {
		t.Errorf("ReadSettings = %+v, want %+v", s, want)
	}
	if got := s.Constants(); !slices.Equal(got, []string{"MailFrom", "AlertEmail", "BackupPublicKey"}) {
		t.Errorf("Constants = %q", got)
	}
	content, err := os.ReadFile(filepath.Join(template, SettingsFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"UsesSMTP", "UsesBackups", "CacheStore", "MailFrom", "AlertEmail", "BackupPublicKey"} {
		if !strings.Contains(string(content), "\t"+name+" = ") {
			t.Errorf("the template has no constant %s any more", name)
		}
	}
	names, err := EnvironmentNames(template)
	if err != nil {
		t.Fatal(err)
	}
	all := Settings{UsesBackups: true, CacheStore: "redis"}.Environment()
	for _, name := range append(append(all, s.Environment()...), "ENV", "BASE_URL", "PORT", "APP_KEY", "PROXY_SECRET") {
		if !slices.Contains(names, name) {
			t.Errorf(".env.example has no %s", name)
		}
	}
}

func TestSettingsOfAProject(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, SettingsFile)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	code := "package settings\n\nconst (\n\tUsesSMTP = false\n\tUsesBackups bool = false\n\tMailFrom = \"Shop <app@shop\" + \".test>\"\n)\n\nvar CacheStore = `redis`\n"
	if err := os.WriteFile(file, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ReadSettings(root)
	if want := (Settings{CacheStore: "redis", MailFrom: "Shop <app@shop.test>"}); err != nil || s != want {
		t.Errorf("ReadSettings = %+v, %v", s, err)
	}
	if got := s.Environment(); !slices.Equal(got, []string{"DATABASE_URL", "MAIL_API_KEY", "REDIS_URL"}) || len(s.Constants()) > 0 {
		t.Errorf("needs %q, and %q", got, s.Constants())
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("// x\nmodule github.com/ana/shop // y\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if path, name, err := Module(root); path != "github.com/ana/shop" || name != "shop" || err != nil {
		t.Errorf("Module = %q, %q, %v", path, name, err)
	}
	for _, name := range []string{"example.com/\x1b[31mshop", "example.com/\u202eshop", "example.com/shop/"} {
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if path, _, err := Module(root); err == nil {
			t.Errorf("accepts the module %q", path)
		} else if strings.Contains(err.Error(), "shop") {
			t.Errorf("the error repeats the name: %q", err)
		}
	}
}
