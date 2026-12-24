package testkit

import (
	"bytes"
	"sync"
)

// Buffer keeps an output that the app writes while the test reads it. The zero
// value is ready to use.
type Buffer struct {
	mu      sync.Mutex
	content bytes.Buffer
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.Write(p)
}

func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.content.String()
}
