package config

import (
	"strings"
	"testing"
)

func valid(overrides map[string]string) func(string) string {
	env := map[string]string{
		"ENV":          "development",
		"DATABASE_URL": "postgres://app:app@127.0.0.1:55432/app",
		"BASE_URL":     "https://app.example.com",
		"MAIL_FROM":    "app@example.com",
		"SMTP_URL":     "smtp://mail.example.com:587",
	}
	for k, v := range overrides {
		env[k] = v
	}
	return func(k string) string { return env[k] }
}

func wantError(t *testing.T, err error, part string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		t.Errorf("error = %v, want it to contain %q", err, part)
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(valid(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Env:         "development",
		DatabaseURL: "postgres://app:app@127.0.0.1:55432/app",
		BaseURL:     "https://app.example.com",
		SMTPURL:     "smtp://mail.example.com:587",
		MailFrom:    "app@example.com",
		Port:        8080,
	}
	if c != want {
		t.Errorf("Load = %+v, want %+v", c, want)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := Load(func(string) string { return "" })
	for _, name := range []string{"ENV must be development, test or production", "DATABASE_URL", "BASE_URL", "MAIL_FROM"} {
		wantError(t, err, name)
	}
}

func TestLoadProductionNeedsHTTPS(t *testing.T) {
	_, err := Load(valid(map[string]string{"ENV": "production", "BASE_URL": "http://x.test"}))
	wantError(t, err, "BASE_URL must start with https://")
}

func TestLoadNeedsSMTPOnlyInProduction(t *testing.T) {
	_, err := Load(valid(map[string]string{"ENV": "production", "SMTP_URL": ""}))
	wantError(t, err, "SMTP_URL")

	if _, err := Load(valid(map[string]string{"ENV": "test", "SMTP_URL": ""})); err != nil {
		t.Errorf("test env without SMTP_URL: %v", err)
	}
}

func TestLoadChecksMailFrom(t *testing.T) {
	for _, from := range []string{"app", "s3cret@", "app@example.com, other@example.com"} {
		_, err := Load(valid(map[string]string{"MAIL_FROM": from}))
		wantError(t, err, "MAIL_FROM must be an email address")
		if err != nil && strings.Contains(err.Error(), from) {
			t.Errorf("error shows the value: %v", err)
		}
	}
	if _, err := Load(valid(map[string]string{"MAIL_FROM": "App <app@example.com>"})); err != nil {
		t.Errorf("an address with a name: %v", err)
	}
}

func TestLoadRejectsBadEnvAndPort(t *testing.T) {
	for _, env := range []string{"", "prod", "Development"} {
		_, err := Load(valid(map[string]string{"ENV": env, "PORT": "70000"}))
		wantError(t, err, "ENV must be development, test or production")
		wantError(t, err, "PORT")
	}
}

func TestLoadNeverPrintsValues(t *testing.T) {
	_, err := Load(valid(map[string]string{"DATABASE_URL": "postgres://u:secret@h/d", "PORT": "abc"}))
	wantError(t, err, "PORT")
	if err != nil && (strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "abc")) {
		t.Errorf("error shows a setting value: %v", err)
	}
}
