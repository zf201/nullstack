// Package config reads the app's settings from the environment.
package config

import (
	"cmp"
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
	// AllowedOrigins are the other sites that may call the API from a browser, in
	// the form in which browsers send them.
	AllowedOrigins []string
	// LogFile is where serve writes the log. Empty: standard output.
	LogFile string

	CacheURL string // memory, postgres, or a redis:// or rediss:// address

	Backup *backup.Config // nil if backups are off
}

// invalid is what is wrong with one setting.
type invalid struct{ setting, problem string }

func (i invalid) Error() string { return i.problem }

// InvalidSettings names the settings that an error of Load is about.
func InvalidSettings(err error) (names []string) {
	var all interface{ Unwrap() []error }
	if errors.As(err, &all) {
		for _, err := range all.Unwrap() {
			if i, ok := errors.AsType[invalid](err); ok {
				names = append(names, i.setting)
			}
		}
	}
	return names
}

// Load reads and checks the settings. It reports all problems at once, and never
// includes a setting's value, because errors end up in logs.
func Load(getenv func(string) string) (Config, error) {
	var problems []error
	problem := func(setting, msg string) { problems = append(problems, invalid{setting, msg}) }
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
		MailFrom:    required("MAIL_FROM"),
		Port:        8080,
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
		if settings.UsesSMTP {
			required("SMTP_URL")
		} else {
			required("MAIL_API_KEY")
		}
		if c.BaseURL != "" && !strings.HasPrefix(c.BaseURL, "https://") {
			problem("BASE_URL", "BASE_URL must start with https:// in production")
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

	if c.MailFrom != "" {
		if _, err := mail.ParseAddress(c.MailFrom); err != nil {
			problem("MAIL_FROM", "MAIL_FROM must be an email address, alone or as Name <address>")
		}
	}

	if v := getenv("PORT"); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			problem("PORT", "PORT must be a number from 1 to 65535")
		}
		c.Port = port
	}

	if v := strings.TrimSpace(getenv("ALLOWED_ORIGINS")); v != "" {
		for i, entry := range strings.Split(v, ",") {
			origin, ok := parseOrigin(entry)
			switch {
			case !ok:
				problem("ALLOWED_ORIGINS", fmt.Sprintf("ALLOWED_ORIGINS: entry %d must be one exact origin, such as https://app.example.com, with no path and no *", i+1))
			case c.Env == "production" && !strings.HasPrefix(origin, "https://"):
				problem("ALLOWED_ORIGINS", fmt.Sprintf("ALLOWED_ORIGINS: entry %d must start with https:// in production", i+1))
			}
			c.AllowedOrigins = append(c.AllowedOrigins, origin)
		}
	}

	c.LogFile = strings.TrimSpace(getenv("LOG_FILE"))
	c.CacheURL = cmp.Or(getenv("CACHE_URL"), "postgres")
	if err := cache.CheckURL(c.CacheURL); err != nil {
		problem("CACHE_URL", "CACHE_URL "+err.Error())
	}

	c.Backup = loadBackup(getenv, c.BaseURL, c.Env == "production", problem)

	if len(problems) > 0 {
		return Config{}, errors.Join(problems...)
	}
	return c, nil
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
