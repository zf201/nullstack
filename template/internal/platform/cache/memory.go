package cache

import (
	"bytes"
	"container/list"
	"context"
	"sync"
	"time"

	"example.com/app/internal/settings"
)

// memoryStore keeps entries in the process, within the limits in settings. Each
// instance of the app has its own, so Forget reaches only one of them.
type memoryStore struct {
	mu      sync.Mutex
	entries map[string]*list.Element // of *memoryEntry
	used    *list.List               // the most recently used entry is in front
	bytes   int
}

type memoryEntry struct {
	key     string
	value   []byte
	expires time.Time
}

func (e *memoryEntry) size() int { return len(e.key) + len(e.value) }

func newMemory() *memoryStore {
	return &memoryStore{entries: map[string]*list.Element{}, used: list.New()}
}

func (m *memoryStore) Get(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	element, found := m.entries[key]
	if !found {
		return nil, false, nil
	}
	entry := element.Value.(*memoryEntry)
	if !time.Now().Before(entry.expires) {
		m.remove(element)
		return nil, false, nil
	}
	m.used.MoveToFront(element)
	return bytes.Clone(entry.value), true, nil
}

func (m *memoryStore) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return errTTL
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if element, found := m.entries[key]; found {
		m.remove(element)
	}
	entry := &memoryEntry{key, value, time.Now().Add(ttl)}
	if entry.size() > settings.CacheMemoryBytes {
		return nil
	}
	entry.value = bytes.Clone(value)
	m.entries[key] = m.used.PushFront(entry)
	m.bytes += entry.size()
	for len(m.entries) > settings.CacheMemoryEntries || m.bytes > settings.CacheMemoryBytes {
		m.remove(m.used.Back())
	}
	return nil
}

func (m *memoryStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if element, found := m.entries[key]; found {
		m.remove(element)
	}
	return nil
}

func (m *memoryStore) remove(element *list.Element) {
	entry := m.used.Remove(element).(*memoryEntry)
	delete(m.entries, entry.key)
	m.bytes -= entry.size()
}
