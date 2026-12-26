// Package config reads the app's settings from the environment, and checks them
// together with what settings.go decides.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/cache"
	"example.com/app/internal/settings"
)

// Config holds every setting of the app.
type Config struct {
	Env         string // development, test or production
	DatabaseURL string
	BaseURL     string
	SMTPURL     string
	MailKey     string // for the API of a mail service, unless settings.UsesSMTP
	MailFrom    string
	Port        int
	// AppKey is the secret for the hashes that only this app can make.
	AppKey []byte
	// ProxySecret is what the web server in front has to send with each request. Empty
	// outside of production, where there is none.
	ProxySecret string
	// AllowedOrigins are the other sites that may call the API from a browser, in
	// the form in which browsers send them.
	AllowedOrigins []string
	// LogFile is where serve writes the log. Empty: standard output.
	LogFile string

	CacheStore string // postgres, memory or redis
	RedisURL   string // only for redis

	Backup *backup.Config // nil if backups are off
	// PGDump is the path of pg_dump, also without backups: one is made before migrations.
	// Empty: the one in PATH.
	PGDump string
}

// choices are the constants of settings.go that have to fit together with the
// environment. The tests try them all, whatever a project has chosen.
type choices struct {
	usesSMTP        bool
	usesBackups     bool
	cacheStore      string
	mailFrom        string
	alertEmail      string
	backupPublicKey string
	backupsKept     int
	allowedOrigins  []string
}

func fromSettings() choices {
	return choices{
		usesSMTP:        settings.UsesSMTP,
		usesBackups:     settings.UsesBackups,
		cacheStore:      settings.CacheStore,
		mailFrom:        settings.MailFrom,
		alertEmail:      settings.AlertEmail,
		backupPublicKey: settings.BackupPublicKey,
		backupsKept:     settings.BackupsKept,
		allowedOrigins:  settings.AllowedOrigins,
	}
}

// settingsFile is where the constants are, for the messages.
const settingsFile = "internal/settings/settings.go"

// invalid is what is wrong with one setting, or with a constant of settings.go.
type invalid struct {
	name, problem string
	constant      bool
}

func (i invalid) Error() string { return i.problem }

// problems collects what is wrong, without the values, because errors end up in logs.
type problems struct{ all []error }

// setting takes the whole message, which names the setting.
func (p *problems) setting(name, msg string) {
	p.all = append(p.all, invalid{name: name, problem: msg})
}

// constant takes the rest of the message, which follows the name and the file.
func (p *problems) constant(name, rest string) {
	p.all = append(p.all, invalid{name: name, problem: name + " in " + settingsFile + rest, constant: true})
}

// InvalidSettings names the settings of the environment that an error of Load is about.
func InvalidSettings(err error) []string { return invalidNames(err, false) }

// InvalidConstants names the constants of settings.go that an error of Load is about.
func InvalidConstants(err error) []string { return invalidNames(err, true) }

func invalidNames(err error, constant bool) (names []string) {
	var all interface{ Unwrap() []error }
	if errors.As(err, &all) {
		for _, err := range all.Unwrap() {
			if i, ok := errors.AsType[invalid](err); ok && i.constant == constant {
				names = append(names, i.name)
			}
		}
	}
	return names
}

// Load reads the settings, and checks them and the constants of settings.go that have
// to fit. It reports all problems at once, and never includes a value.
func Load(getenv func(string) string) (Config, error) { return load(getenv, fromSettings()) }

func load(getenv func(string) string, choice choices) (Config, error) {
	var found problems
	problem := found.setting
	required := func(name string) string {
		v := getenv(name)
		if v == "" {
			problem(name, name+" is required")
		}
		return v
	}

	c := Config{
		Env:         getenv("ENV"),
		DatabaseURL: required("DATABASE_URL"),
		BaseURL:     required("BASE_URL"),
		SMTPURL:     getenv("SMTP_URL"),
		MailKey:     getenv("MAIL_API_KEY"),
		MailFrom:    choice.mailFrom,
		Port:        8080,
		PGDump:      getenv("BACKUP_PG_DUMP"),
	}

	if c.BaseURL != "" {
		origin, ok := parseOrigin(strings.TrimSuffix(c.BaseURL, "/"))
		if !ok {
			problem("BASE_URL", "BASE_URL must be the address of the app without a path, such as https://app.example.com")
		}
		c.BaseURL = origin
	}

	switch c.Env {
	case "development", "test":
		if c.BaseURL != "" && !onThisComputer(c.BaseURL) {
			problem("BASE_URL", "BASE_URL must be on this computer, such as http://127.0.0.1:5173, because ENV="+c.Env+" has fewer checks; a server needs ENV=production")
		}
	case "production":
		if choice.usesSMTP {
			required("SMTP_URL")
		} else {
			required("MAIL_API_KEY")
		}
		if c.BaseURL != "" && !strings.HasPrefix(c.BaseURL, "https://") {
			problem("BASE_URL", "BASE_URL must start with https:// in production")
		}
		if c.ProxySecret = required("PROXY_SECRET"); c.ProxySecret != "" && !goodProxySecret(c.ProxySecret) {
			problem("PROXY_SECRET", "PROXY_SECRET must be at least 32 random characters, only letters, digits and + / = _ . ~ -; make one with: openssl rand -hex 32")
		}
	default:
		// No default: a server that lacks the setting must not start with the checks
		// of development, which are fewer.
		problem("ENV", "ENV must be development, test or production")
	}

	if v := required("APP_KEY"); v != "" {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v))
		if err != nil || len(key) < 32 || len(slices.Compact(slices.Sorted(slices.Values(key)))) < 12 { // the last: a repeated word
			problem("APP_KEY", "APP_KEY must be at least 32 random bytes in base64; make one with: openssl rand -base64 32")
		}
		c.AppKey = key
	}

	if v := getenv("PORT"); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			problem("PORT", "PORT must be a number from 1 to 65535")
		}
		c.Port = port
	}

	c.LogFile = strings.TrimSpace(getenv("LOG_FILE"))

	production := c.Env == "production"
	checkAddress(&found, "MailFrom", c.MailFrom, production)
	c.AllowedOrigins = loadOrigins(&found, choice.allowedOrigins, production)

	switch c.CacheStore = choice.cacheStore; c.CacheStore {
	case "postgres", "memory":
	case "redis":
		c.RedisURL = required("REDIS_URL")
		if err := cache.CheckRedisURL(c.RedisURL); err != nil && c.RedisURL != "" {
			problem("REDIS_URL", "REDIS_URL "+err.Error())
		}
	default:
		found.constant("CacheStore", " must be postgres, memory or redis")
	}

	if choice.backupsKept < 1 { // "app backup --keep" works without UsesBackups too
		found.constant("BackupsKept", " must be at least 1, or a deploy would delete the backup that it makes")
	}
	if choice.usesBackups {
		c.Backup = loadBackup(&found, getenv, choice, c.BaseURL, production)
	}

	if len(found.all) > 0 {
		return Config{}, errors.Join(found.all...)
	}
	return c, nil
}

// proxySecret has only characters that mean nothing special in the files of a web server,
// or in a header, where a comma would start another value.
var proxySecret = regexp.MustCompile(`^[A-Za-z0-9+/=_.~-]{32,}$`)

// goodProxySecret also refuses a repeated word.
func goodProxySecret(s string) bool {
	return proxySecret.MatchString(s) && len(slices.Compact(slices.Sorted(slices.Values([]byte(s))))) >= 8
}

// exampleAddress matches the domains that nobody can have, and those under them.
var exampleAddress = regexp.MustCompile(`(?i)[@.]example(\.(com|org|net))?$`)

// checkAddress checks a constant that holds an email address. Only production needs a
// real one.
func checkAddress(found *problems, name, value string, production bool) {
	address, err := mail.ParseAddress(value)
	switch {
	case err != nil:
		found.constant(name, " must be an email address, alone or as Name <address>")
	case production && exampleAddress.MatchString(address.Address):
		found.constant(name, " is still an example: production needs an address of yours")
	}
}

// loadOrigins leaves out in production what is only for a developer's own computer.
func loadOrigins(found *problems, all []string, production bool) (origins []string) {
	for i, entry := range all {
		origin, ok := parseOrigin(entry)
		local := ok && strings.HasPrefix(origin, "http://")
		switch {
		case !ok:
			found.constant("AllowedOrigins", fmt.Sprintf(": entry %d must be one exact origin, such as https://app.example.com, with no path and no *", i+1))
		case local && !onThisComputer(origin):
			found.constant("AllowedOrigins", fmt.Sprintf(": entry %d must start with https://, because only this computer may do without, such as http://localhost:5173", i+1))
		case !local || !production:
			origins = append(origins, origin)
		}
	}
	return origins
}

// onThisComputer reports whether an address always means the computer that asks:
// localhost, a name under it, or a loopback address.
func onThisComputer(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	name := u.Hostname()
	return name == "localhost" || strings.HasSuffix(name, ".localhost") || net.ParseIP(name).IsLoopback()
}

// HTTPS reports whether people reach the app over https.
func (c Config) HTTPS() bool { return strings.HasPrefix(strings.ToLower(c.BaseURL), "https://") }

// originPattern holds a scheme, a host name or IPv6 address, and maybe a port.
// Browsers send international names in their ASCII form, so only that can match.
var originPattern = regexp.MustCompile(`^(https?)://([a-z0-9._-]+|\[[0-9a-f:.]+\])(?::([1-9][0-9]{0,4}))?$`)

// parseOrigin returns the origin in the form in which browsers send it: in lower
// case, and without the port if it is the usual one.
func parseOrigin(s string) (string, bool) {
	m := originPattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if m == nil {
		return "", false
	}
	scheme, host, port := m[1], m[2], m[3]
	if n, _ := strconv.Atoi(port); n > 65535 {
		return "", false
	}
	origin := scheme + "://" + host
	if port != "" && port != map[string]string{"http": "80", "https": "443"}[scheme] {
		origin += ":" + port
	}
	return origin, true
}
