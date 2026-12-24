// Package config reads the app's settings from the environment.
package config

import (
	"errors"
	"net/mail"
	"strconv"
	"strings"
)

// Config holds every setting of the app.
type Config struct {
	Env         string // development, test or production
	DatabaseURL string
	BaseURL     string
	SMTPURL     string
	MailFrom    string
	Port        int
}

// Load reads and checks the settings. It reports all problems at once, and never
// includes a setting's value, because errors end up in logs.
func Load(getenv func(string) string) (Config, error) {
	var problems []error
	problem := func(msg string) { problems = append(problems, errors.New(msg)) }
	required := func(name string) string {
		v := getenv(name)
		if v == "" {
			problem(name + " is required")
		}
		return v
	}

	c := Config{
		Env:         getenv("ENV"),
		DatabaseURL: required("DATABASE_URL"),
		BaseURL:     required("BASE_URL"),
		SMTPURL:     getenv("SMTP_URL"),
		MailFrom:    required("MAIL_FROM"),
		Port:        8080,
	}

	switch c.Env {
	case "development", "test":
	case "production":
		required("SMTP_URL")
		if c.BaseURL != "" && !strings.HasPrefix(c.BaseURL, "https://") {
			problem("BASE_URL must start with https:// in production")
		}
	default:
		// No default: development signs everyone in, so a server that lacks the
		// setting must not start.
		problem("ENV must be development, test or production")
	}

	if c.MailFrom != "" {
		if _, err := mail.ParseAddress(c.MailFrom); err != nil {
			problem("MAIL_FROM must be an email address, alone or as Name <address>")
		}
	}

	if v := getenv("PORT"); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			problem("PORT must be a number from 1 to 65535")
		}
		c.Port = port
	}

	if len(problems) > 0 {
		return Config{}, errors.Join(problems...)
	}
	return c, nil
}
