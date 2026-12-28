// Package mail sends the app's email.
package mail

import (
	"context"
	"fmt"
	"io"
	"strings"
)

// Message is one email to one address. New writes both Text and HTML, which say the same.
// Without HTML, which is optional, the mail is only text.
type Message struct {
	To, Subject, Text, HTML string
}

// Sender delivers messages. It can be used by many goroutines at once.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

type console struct{ w io.Writer }

// NewConsole returns a sender for development, which prints every message to w
// with its full address, unlike the log.
func NewConsole(w io.Writer) Sender {
	return console{w}
}

func (c console) Send(_ context.Context, m Message) error {
	_, err := fmt.Fprintf(c.w, "\n--- mail ---\nTo: %s\nSubject: %s\n\n%s\n--- end of mail ---\n\n",
		m.To, oneLine(m.Subject), strings.TrimSpace(m.Text))
	return err
}

// oneLine keeps a line break in a subject, which often holds what a user typed,
// from starting a new header.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
