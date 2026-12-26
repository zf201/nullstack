package testkit

import (
	"context"
	"slices"
	"sync"

	"example.com/app/internal/platform/mail"
)

// Outbox is a mail.Sender that keeps the messages. The zero value is ready to use.
type Outbox struct {
	// Err is what sending fails with, if it is set.
	Err error

	mu   sync.Mutex
	sent []mail.Message
}

// Send keeps the message, or fails with Err and keeps nothing.
func (o *Outbox) Send(_ context.Context, m mail.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.Err != nil {
		return o.Err
	}
	o.sent = append(o.sent, m)
	return nil
}

// Sent returns the messages in the order in which they were sent.
func (o *Outbox) Sent() []mail.Message {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.sent)
}
