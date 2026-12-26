package config

import (
	"encoding/base64"
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.com/app/internal/settings"
)

// usual are choices that no rule objects to. The tests of the constants do not use
// settings.go, so that a project can change it.
func usual() choices {
	return choices{usesSMTP: true, cacheStore: "postgres", mailFrom: "app@shop.test", backupsKept: 1}
}

// chosen is usual with a change.
func chosen(change func(*choices)) choices {
	c := usual()
	change(&c)
	return c
}

const proxySecretOfTests = "0123456789abcdef0123456789abcdef"

func valid(overrides map[string]string) func(string) string {
	env := map[string]string{
		"ENV":          "development",
		"DATABASE_URL": "postgres://app:app@127.0.0.1:5432/app",
		"BASE_URL":     "http://127.0.0.1:8080",
		"APP_KEY":      "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"SMTP_URL":     "smtp://mail.example.com:587",
		"MAIL_API_KEY": "key",
		"PROXY_SECRET": proxySecretOfTests,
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
	c, err := load(valid(nil), usual())
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Env:         "development",
		DatabaseURL: "postgres://app:app@127.0.0.1:5432/app",
		BaseURL:     "http://127.0.0.1:8080",
		SMTPURL:     "smtp://mail.example.com:587",
		MailKey:     "key",
		MailFrom:    "app@shop.test",
		AppKey:      []byte("0123456789abcdef0123456789abcdef"),
		Port:        8080,
		CacheStore:  "postgres",
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("Load = %+v, want %+v", c, want)
	}
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := load(func(string) string { return "" }, usual())
	for _, name := range []string{"ENV must be development, test or production", "DATABASE_URL", "BASE_URL", "APP_KEY"} {
		wantError(t, err, name)
	}
}

func TestInvalidSettings(t *testing.T) {
	_, err := load(valid(map[string]string{"BASE_URL": "", "APP_KEY": "x", "PORT": "x"}), chosen(func(c *choices) {
		c.mailFrom, c.allowedOrigins, c.cacheStore, c.backupsKept = "x", []string{"*"}, "x", 0
	}))
	if got, want := InvalidSettings(err), []string{"BASE_URL", "APP_KEY", "PORT"}; !slices.Equal(got, want) {
		t.Errorf("InvalidSettings = %q, want %q", got, want)
	}
	if got, want := InvalidConstants(err), []string{"MailFrom", "AllowedOrigins", "CacheStore", "BackupsKept"}; !slices.Equal(got, want) {
		t.Errorf("InvalidConstants = %q, want %q", got, want)
	}
	for _, name := range InvalidConstants(err) {
		wantError(t, err, name+" in internal/settings/settings.go")
	}
}

// Load takes the choices of settings.go, and each reaches its place.
func TestLoadPassesTheChoicesOn(t *testing.T) {
	want := choices{
		usesSMTP: settings.UsesSMTP, usesBackups: settings.UsesBackups, cacheStore: settings.CacheStore, mailFrom: settings.MailFrom,
		alertEmail: settings.AlertEmail, backupPublicKey: settings.BackupPublicKey, backupsKept: settings.BackupsKept, allowedOrigins: settings.AllowedOrigins,
	}
	if got := fromSettings(); !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %+v, want %+v", got, want)
	}
	env := valid(map[string]string{"REDIS_URL": "redis://127.0.0.1:1"})
	c, err := Load(env)
	if err != nil {
		t.Fatalf("settings.go does not work in development: %v", err)
	}
	if same, err := load(env, want); err != nil || !reflect.DeepEqual(c, same) {
		t.Errorf("Load = %+v, want %+v, %v", c, same, err)
	}
}

func TestLoadProductionNeedsHTTPS(t *testing.T) {
	_, err := load(valid(map[string]string{"ENV": "production", "BASE_URL": "http://x.test"}), usual())
	wantError(t, err, "BASE_URL must start with https://")
}

func TestLoadNeedsALongAppKey(t *testing.T) {
	for _, key := range []string{"s3cret", "c2VjcmV0", "0123456789abcdef0123456789abcde", "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZQ==",
		strings.Repeat("A", 44), base64.StdEncoding.EncodeToString([]byte(strings.Repeat("changeme", 5)))} {
		_, err := load(valid(map[string]string{"APP_KEY": key}), usual())
		wantError(t, err, "openssl rand -base64 32")
		if err != nil && strings.Contains(err.Error(), key) {
			t.Errorf("error shows the value: %v", err)
		}
	}
}

func TestProductionNeedsAProxySecret(t *testing.T) {
	with := func(env, secret string) (Config, error) {
		address := "http://127.0.0.1:8080"
		if env == "production" {
			address = "https://app.example.com"
		}
		return load(valid(map[string]string{"ENV": env, "BASE_URL": address, "PROXY_SECRET": secret}), usual())
	}
	_, err := with("production", "")
	wantError(t, err, "PROXY_SECRET is required")
	for _, secret := range []string{"s3cret", proxySecretOfTests[1:], strings.Repeat("s3cret", 10), "s3cret, " + proxySecretOfTests, proxySecretOfTests + "\"", proxySecretOfTests + "\n", proxySecretOfTests + "š"} {
		_, err := with("production", secret)
		wantError(t, err, "PROXY_SECRET must be at least 32 random characters")
		if got := InvalidSettings(err); !slices.Equal(got, []string{"PROXY_SECRET"}) {
			t.Errorf("InvalidSettings = %q", got)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("error shows the value: %v", err)
		}
	}
	for _, secret := range []string{proxySecretOfTests, "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="} {
		if c, err := with("production", secret); err != nil || c.ProxySecret != secret {
			t.Errorf("ProxySecret = %q, %v; want %q", c.ProxySecret, err, secret)
		}
	}
	// No web server stands in front there, so nothing would send it.
	for _, env := range []string{"development", "test"} {
		for _, secret := range []string{"", "x", proxySecretOfTests} {
			if c, err := with(env, secret); err != nil || c.ProxySecret != "" {
				t.Errorf("%s: ProxySecret = %q, %v; want none", env, c.ProxySecret, err)
			}
		}
	}
}

// A backup before migrations needs it too.
func TestPGDumpIsReadWithoutBackups(t *testing.T) {
	c, err := load(valid(map[string]string{"BACKUP_PG_DUMP": "/opt/pg_dump"}), usual())
	if err != nil || c.Backup != nil || c.PGDump != "/opt/pg_dump" {
		t.Errorf("PGDump = %q, %v; want the path", c.PGDump, err)
	}
}

func TestBaseURLIsAnOrigin(t *testing.T) {
	for address, want := range map[string]string{
		"https://App.example.com/": "https://app.example.com", "https://app.example.com:443": "https://app.example.com", "https://app.example.com:8443": "https://app.example.com:8443",
	} {
		c, err := load(valid(map[string]string{"ENV": "production", "BASE_URL": address}), usual())
		if err != nil || c.BaseURL != want {
			t.Errorf("%s: BaseURL = %q, %v; want %q", address, c.BaseURL, err, want)
		}
	}
	for _, address := range []string{"https://app.example.com/shop", "https://app.example.com?a=b", "https://ana@app.example.com", "https://", "app.example.com", "ftp://app.example.com"} {
		_, err := load(valid(map[string]string{"ENV": "production", "BASE_URL": address}), usual())
		wantError(t, err, "BASE_URL must be")
	}
}

// Development prints codes, and has a user whom everybody knows.
func TestOnlyProductionIsForOthers(t *testing.T) {
	for _, env := range []string{"development", "test"} {
		for _, address := range []string{"http://localhost:5173", "http://127.0.0.1", "http://[::1]:5173", "http://shop.localhost"} {
			if _, err := load(valid(map[string]string{"ENV": env, "BASE_URL": address}), usual()); err != nil {
				t.Errorf("%s at %s: %v", env, address, err)
			}
		}
		for _, address := range []string{"https://app.example.com", "http://192.0.2.1", "http://localhost.example.com"} {
			_, err := load(valid(map[string]string{"ENV": env, "BASE_URL": address}), usual())
			wantError(t, err, "a server needs ENV=production")
		}
	}
}

func TestHTTPS(t *testing.T) {
	for address, want := range map[string]bool{"https://app.example.com": true, "HTTPS://app.example.com": true, "http://127.0.0.1:8080": false, "": false} {
		if got := (Config{BaseURL: address}).HTTPS(); got != want {
			t.Errorf("%q: HTTPS = %t, want %t", address, got, want)
		}
	}
}

func TestLoadNeedsMailOnlyInProduction(t *testing.T) {
	for _, usesSMTP := range []bool{true, false} {
		name, other := "SMTP_URL", "MAIL_API_KEY"
		if !usesSMTP {
			name, other = other, name
		}
		c := chosen(func(c *choices) { c.usesSMTP = usesSMTP })
		production := map[string]string{"ENV": "production", "BASE_URL": "https://app.example.com", other: ""}
		if _, err := load(valid(production), c); err != nil {
			t.Errorf("usesSMTP %t without %s: %v", usesSMTP, other, err)
		}
		production[name] = ""
		_, err := load(valid(production), c)
		wantError(t, err, name+" is required")
		if _, err := load(valid(map[string]string{"ENV": "test", name: ""}), c); err != nil {
			t.Errorf("test env without %s: %v", name, err)
		}
	}
}

func TestLoadChecksMailFrom(t *testing.T) {
	from := func(address string) choices { return chosen(func(c *choices) { c.mailFrom = address }) }
	production := valid(map[string]string{"ENV": "production", "BASE_URL": "https://app.example.com"})
	for _, address := range []string{"", "app", "s3cret@", "app@shop.test, other@shop.test"} {
		_, err := load(valid(nil), from(address))
		wantError(t, err, "MailFrom in internal/settings/settings.go must be an email address")
		if err != nil && address != "" && strings.Contains(err.Error(), address) {
			t.Errorf("error shows the value: %v", err)
		}
	}
	for _, address := range []string{"app@example.com", "Shop <app@Example.org>", "app@mail.example.net", "app@shop.example"} {
		_, err := load(production, from(address))
		wantError(t, err, "MailFrom in internal/settings/settings.go is still an example")
		if _, err := load(valid(nil), from(address)); err != nil {
			t.Errorf("%s in development: %v", address, err)
		}
	}
	for _, address := range []string{"Shop <app@shop.test>", "app@myexample.com", "app@example.com.shop.test", "example.com@shop.test"} {
		if _, err := load(production, from(address)); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestLoadRejectsBadEnvAndPort(t *testing.T) {
	for _, env := range []string{"", "prod", "Development"} {
		_, err := load(valid(map[string]string{"ENV": env, "PORT": "70000"}), usual())
		wantError(t, err, "ENV must be development, test or production")
		wantError(t, err, "PORT")
	}
}

func origins(all ...string) choices {
	return chosen(func(c *choices) { c.allowedOrigins = all })
}

func TestLoadAllowedOrigins(t *testing.T) {
	for _, c := range []struct{ all, development, production []string }{
		{nil, nil, nil},
		{[]string{" https://App.Example.com ", "HTTPS://b.example.com:8443"}, []string{"https://app.example.com", "https://b.example.com:8443"}, []string{"https://app.example.com", "https://b.example.com:8443"}},
		// Browsers leave the usual port out.
		{[]string{"https://a.example.com:443", "http://localhost:80"}, []string{"https://a.example.com", "http://localhost"}, []string{"https://a.example.com"}},
		// Those of a developer are of no use on a server.
		{[]string{"http://localhost:5173", "https://a.example.com", "http://[::1]:5173", "http://127.0.0.1:443"},
			[]string{"http://localhost:5173", "https://a.example.com", "http://[::1]:5173", "http://127.0.0.1:443"}, []string{"https://a.example.com"}},
	} {
		for env, want := range map[string][]string{"development": c.development, "test": c.development, "production": c.production} {
			address := "http://127.0.0.1:8080"
			if env == "production" {
				address = "https://app.example.com"
			}
			got, err := load(valid(map[string]string{"ENV": env, "BASE_URL": address}), origins(c.all...))
			if err != nil || !slices.Equal(got.AllowedOrigins, want) {
				t.Errorf("%q in %s = %q, %v; want %q", c.all, env, got.AllowedOrigins, err, want)
			}
		}
	}
}

func TestLoadRejectsInexactOrigins(t *testing.T) {
	for _, origin := range []string{
		"", "*", "null", "https://*", "https://*.example.com", "app.example.com", "//app.example.com", "ftp://app.example.com",
		"https://", "https://app.example.com/", "https://app.example.com/path", "https://app.example.com?q", "https://app.example.com#",
		"https://user@app.example.com", "https://app.example.com:", "https://app.example.com:0", "https://app.example.com:0443",
		"https://app.example.com:65536", "https://app.example.com https://b.example.com", "https://app.example.com,https://b.example.com", "https://žan.example.com",
	} {
		_, err := load(valid(map[string]string{"PORT": "x"}), origins("https://good.example.com", origin))
		wantError(t, err, "AllowedOrigins in internal/settings/settings.go: entry 2 must be one exact origin")
		wantError(t, err, "PORT") // listed with the others
		if err != nil && strings.Contains(err.Error(), "good.example.com") {
			t.Errorf("error shows the value: %v", err)
		}
	}
}

func TestLoadAllowsHTTPOriginsOnlyOnThisComputer(t *testing.T) {
	for env, address := range map[string]string{"development": "http://127.0.0.1:8080", "production": "https://app.example.com"} {
		for _, origin := range []string{"http://b.example.com", "http://192.0.2.1:5173", "http://localhost.example.com"} {
			_, err := load(valid(map[string]string{"ENV": env, "BASE_URL": address}), origins("https://a.example.com", origin))
			wantError(t, err, "AllowedOrigins in internal/settings/settings.go: entry 2 must start with https://")
		}
	}
}

func TestLoadNeverPrintsValues(t *testing.T) {
	_, err := load(valid(map[string]string{"DATABASE_URL": "postgres://u:secret@h/d", "PORT": "abc"}), usual())
	wantError(t, err, "PORT")
	if err != nil && (strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "abc")) {
		t.Errorf("error shows a setting value: %v", err)
	}
}

func TestLoadLogFile(t *testing.T) {
	c, err := load(valid(map[string]string{"LOG_FILE": " /var/log/app.log "}), usual())
	if err != nil || c.LogFile != "/var/log/app.log" {
		t.Errorf("LogFile = %q, %v; want the path", c.LogFile, err)
	}
}

func store(name string) choices { return chosen(func(c *choices) { c.cacheStore = name }) }

func TestLoadCacheStore(t *testing.T) {
	const address = "redis://:s3cret@127.0.0.1:6379/1"
	for name, want := range map[string]string{"postgres": "", "memory": "", "redis": address} {
		c, err := load(valid(map[string]string{"REDIS_URL": address}), store(name))
		if err != nil || c.CacheStore != name || c.RedisURL != want {
			t.Errorf("%s = %q, %q, %v; want the address %q", name, c.CacheStore, c.RedisURL, err, want)
		}
		if name == "redis" {
			continue
		}
		for _, unused := range []string{"", "s3cret"} {
			if _, err := load(valid(map[string]string{"REDIS_URL": unused}), store(name)); err != nil {
				t.Errorf("%s with REDIS_URL=%q: %v; want it ignored", name, unused, err)
			}
		}
	}
	for _, name := range []string{"", "Memory", "s3cret", address} {
		_, err := load(valid(map[string]string{"PORT": "x"}), store(name))
		wantError(t, err, "CacheStore in internal/settings/settings.go must be postgres, memory or redis")
		wantError(t, err, "PORT") // listed with the others
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error shows the value: %v", err)
		}
	}
}

func TestRedisNeedsItsAddressEverywhere(t *testing.T) {
	for env, address := range map[string]string{"development": "http://127.0.0.1:8080", "test": "http://127.0.0.1:8080", "production": "https://app.example.com"} {
		_, err := load(valid(map[string]string{"ENV": env, "BASE_URL": address}), store("redis"))
		wantError(t, err, "REDIS_URL is required")
	}
	for _, value := range []string{"memory", "mysql://x", "redis://user:s3cret/x@host"} {
		_, err := load(valid(map[string]string{"REDIS_URL": value, "PORT": "x"}), store("redis"))
		wantError(t, err, "REDIS_URL must be a redis:// or rediss:// address")
		wantError(t, err, "PORT") // listed with the others
		if err != nil && (strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "mysql")) {
			t.Errorf("error shows the value: %v", err)
		}
	}
}
