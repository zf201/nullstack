package main

import (
	"errors"
	"fmt"
	"io"

	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/mail"
	"example.com/app/internal/settings"
)

// newSender decides how all mail leaves the app, also the codes to sign in. Without a
// mail server or service it prints the mail, which production does not allow.
func newSender(cfg config.Config, stdout io.Writer) (mail.Sender, error) {
	if !settings.UsesSMTP {
		if cfg.MailKey == "" {
			return mail.NewConsole(stdout), nil
		}
		// Return the sender of your mail service here:
		// https://github.com/zf201/nullstack/blob/main/docs/jobs-and-mail.md#use-a-mail-service
		return nil, errors.New("settings.UsesSMTP is false, but newSender in cmd/app/mail.go has no mail service yet")
	}
	if cfg.SMTPURL == "" {
		return mail.NewConsole(stdout), nil
	}
	sender, err := mail.NewSMTP(cfg.SMTPURL, cfg.MailFrom)
	if err != nil {
		return nil, fmt.Errorf("SMTP_URL %w", err)
	}
	return sender, nil
}
