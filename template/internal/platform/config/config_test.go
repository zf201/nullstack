package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func valid(overrides map[string]string) func(string) string {
	env := map[string]string{
		"BACKUP":       "off",
		"ENV":          "development",
		"DATABASE_URL": "postgres://app:app@127.0.0.1:5432/app",
		"BASE_URL":     "http://127.0.0.1:8080",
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
		DatabaseURL: "postgres://app:app@127.0.0.1:5432/app",
		BaseURL:     "http://127.0.0.1:8080",
		SMTPURL:     "smtp://mail.example.com:587",
		MailFrom:    "app@example.com",
		Port:        8080,
		CacheURL:    "postgres",
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("Load = %+v, want %+v", c, want)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := Load(func(string) string { return "" })
	for _, name := range []string{"ENV must be development, test or production", "DATABASE_URL", "BASE_URL", "MAIL_FROM"} {
		wantError(t, err, name)
	}
}

func TestInvalidSettings(t *testing.T) {
	_, err := Load(valid(map[string]string{
		"BASE_URL": "https://app.example.com", "MAIL_FROM": "x", "PORT": "x", "ALLOWED_ORIGINS": "*", "CACHE_URL": "x",
	}))
	want := []string{"BASE_URL", "MAIL_FROM", "PORT", "ALLOWED_ORIGINS", "CACHE_URL"}
	if got := InvalidSettings(err); !slices.Equal(got, want) {
		t.Errorf("InvalidSettings = %q, want %q", got, want)
	}
}

func TestLoadProductionNeedsHTTPS(t *testing.T) {
	_, err := Load(valid(map[string]string{"ENV": "production", "BASE_URL": "http://x.test"}))
	wantError(t, err, "BASE_URL must start with https://")
}

// Development signs everyone in, so a server must not start with it.
func TestLoadAllowsDevelopmentOnlyOnThisComputer(t *testing.T) {
	for _, address := range []string{
		"http://localhost:8080", "https://LocalHost", "http://shop.localhost:8080", "http://a.b.localhost",
		"http://127.0.0.1:8080", "http://127.1.2.3", "http://[::1]:8080",
	} {
		if _, err := Load(valid(map[string]string{"BASE_URL": address})); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, address := range []string{
		"https://app.example.com", "http://localhost.example.com", "http://notlocalhost", "http://.localhost.example.com",
		"http://localhost@app.example.com", "http://app.example.com/localhost", "http://10.0.0.5:8080", "http://0.0.0.0:8080",
		"http://[2001:db8::1]", "http://[fe80::1]", "localhost:8080", "localhost", "http://", "http://s3cret\x7f",
	} {
		_, err := Load(valid(map[string]string{"BASE_URL": address, "PORT": "x"}))
		wantError(t, err, "ENV=development signs everyone in")
		wantError(t, err, "PORT") // listed with the others
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error shows the value: %v", err)
		}
	}
	for _, env := range []string{"test", "production"} {
		if _, err := Load(valid(map[string]string{"ENV": env, "BASE_URL": "https://app.example.com"})); err != nil {
			t.Errorf("%s: %v", env, err)
		}
	}
	_, err := Load(valid(map[string]string{"BASE_URL": ""}))
	if err == nil || strings.Contains(err.Error(), "signs everyone in") {
		t.Errorf("error = %v, want only that BASE_URL is required", err)
	}
}

func TestLoadNeedsSMTPOnlyInProduction(t *testing.T) {
	_, err := Load(valid(map[string]string{"ENV": "production", "BASE_URL": "https://app.example.com", "SMTP_URL": ""}))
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

func TestLoadAllowedOrigins(t *testing.T) {
	for value, want := range map[string][]string{
		"":                        nil,
		"  ":                      nil,
		"https://app.example.com": {"https://app.example.com"},
		" https://App.Example.com , HTTPS://b.example.com:8443": {"https://app.example.com", "https://b.example.com:8443"},
		"http://localhost:5173,http://[::1]:5173":               {"http://localhost:5173", "http://[::1]:5173"},
		// Browsers leave the usual port out.
		"https://a.example.com:443,http://b.example.com:80,http://c.example.com:443": {"https://a.example.com", "http://b.example.com", "http://c.example.com:443"},
	} {
		c, err := Load(valid(map[string]string{"ALLOWED_ORIGINS": value}))
		if err != nil || !slices.Equal(c.AllowedOrigins, want) {
			t.Errorf("%q = %q, %v; want %q", value, c.AllowedOrigins, err, want)
		}
	}
}

func TestLoadRejectsInexactOrigins(t *testing.T) {
	for _, origin := range []string{
		"*", "null", "https://*", "https://*.example.com", "app.example.com", "//app.example.com", "ftp://app.example.com",
		"https://", "https://app.example.com/", "https://app.example.com/path", "https://app.example.com?q", "https://app.example.com#",
		"https://user@app.example.com", "https://app.example.com:", "https://app.example.com:0", "https://app.example.com:0443",
		"https://app.example.com:65536", "https://app.example.com https://b.example.com", "https://žan.example.com",
	} {
		_, err := Load(valid(map[string]string{"ALLOWED_ORIGINS": "https://good.example.com," + origin, "PORT": "x"}))
		wantError(t, err, "ALLOWED_ORIGINS: entry 2 must be")
		wantError(t, err, "PORT") // listed with the others
		if err != nil && strings.Contains(err.Error(), "good.example.com") {
			t.Errorf("error shows the value: %v", err)
		}
	}
	_, err := Load(valid(map[string]string{"ALLOWED_ORIGINS": "https://good.example.com,"}))
	wantError(t, err, "ALLOWED_ORIGINS: entry 2 must be")
}

func TestLoadAllowsHTTPOriginsOnlyOutsideProduction(t *testing.T) {
	_, err := Load(valid(map[string]string{"ENV": "production", "BASE_URL": "https://app.example.com", "ALLOWED_ORIGINS": "https://a.example.com,http://b.example.com"}))
	wantError(t, err, "ALLOWED_ORIGINS: entry 2 must start with https:// in production")
	if _, err := Load(valid(map[string]string{"ENV": "test", "ALLOWED_ORIGINS": "http://b.example.com"})); err != nil {
		t.Errorf("http outside production: %v", err)
	}
}

func TestLoadNeverPrintsValues(t *testing.T) {
	_, err := Load(valid(map[string]string{"DATABASE_URL": "postgres://u:secret@h/d", "PORT": "abc"}))
	wantError(t, err, "PORT")
	if err != nil && (strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "abc")) {
		t.Errorf("error shows a setting value: %v", err)
	}
}

func TestLoadLogFile(t *testing.T) {
	c, err := Load(valid(map[string]string{"LOG_FILE": " /var/log/app.log "}))
	if err != nil || c.LogFile != "/var/log/app.log" {
		t.Errorf("LogFile = %q, %v; want the path", c.LogFile, err)
	}
}

func TestLoadCacheURL(t *testing.T) {
	for value, want := range map[string]string{"": "postgres", "postgres": "postgres", "memory": "memory", "redis://:s3cret@127.0.0.1:6379/1": "redis://:s3cret@127.0.0.1:6379/1"} {
		c, err := Load(valid(map[string]string{"CACHE_URL": value}))
		if err != nil || c.CacheURL != want {
			t.Errorf("%q = %q, %v; want %q", value, c.CacheURL, err, want)
		}
	}
	for _, value := range []string{"mysql://x", "redis://user:s3cret/x@host"} {
		_, err := Load(valid(map[string]string{"CACHE_URL": value, "PORT": "x"}))
		wantError(t, err, "CACHE_URL must be memory, postgres, or a redis:// or rediss:// address")
		wantError(t, err, "PORT") // listed with the others
		if err != nil && (strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "mysql")) {
			t.Errorf("error shows the value: %v", err)
		}
	}
}
