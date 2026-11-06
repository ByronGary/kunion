package finops

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"
)

// MemoryStore is a Store in memory, for tests and the demo.
type MemoryStore struct {
	mu       sync.Mutex
	accounts map[string]*memAccount
}

type memAccount struct {
	rows    []Row
	docs    map[string]json.RawMessage
	version int64
}

var _ Store = (*MemoryStore)(nil)

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore { return &MemoryStore{accounts: map[string]*memAccount{}} }

func (m *MemoryStore) account(source string) *memAccount {
	a, ok := m.accounts[source]
	if !ok {
		a = &memAccount{docs: map[string]json.RawMessage{}}
		m.accounts[source] = a
	}
	return a
}

// Replace implements Store.
func (m *MemoryStore) Replace(_ context.Context, source string, cube Cube, g Granularity, from, to time.Time, rows []Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.account(source)
	a.rows = slices.DeleteFunc(a.rows, func(r Row) bool {
		return r.Cube == cube && r.Granularity == g && !r.Start.Before(from) && r.Start.Before(to)
	})
	for _, r := range rows {
		r.Cube, r.Granularity = cube, g
		if r.Start.Before(from) || !r.Start.Before(to) {
			continue
		}
		a.rows = append(a.rows, r)
	}
	a.version++
	return nil
}

// Load implements Store.
func (m *MemoryStore) Load(_ context.Context, source string) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.account(source).rows), nil
}

// PruneDays implements Store.
func (m *MemoryStore) PruneDays(_ context.Context, source string, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.account(source)
	n := len(a.rows)
	a.rows = slices.DeleteFunc(a.rows, func(r Row) bool { return r.Granularity == Day && r.Start.Before(before) })
	if len(a.rows) != n {
		a.version++
	}
	return nil
}

// GetDoc implements Store.
func (m *MemoryStore) GetDoc(_ context.Context, source, key string) (json.RawMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.account(source).docs[key]
	if !ok {
		return nil, ErrNotFound
	}
	return slices.Clone(b), nil
}

// PutDoc implements Store.
func (m *MemoryStore) PutDoc(_ context.Context, source, key string, value json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.account(source)
	a.docs[key] = slices.Clone(value)
	a.version++
	return nil
}

// Version implements Store.
func (m *MemoryStore) Version(_ context.Context, source string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.account(source).version, nil
}

// Static serves a fixed dataset and status (the demo, tests).
type Static struct {
	D *Dataset
	S Status
}

// Dataset returns the fixed dataset.
func (s Static) Dataset() *Dataset { return s.D }

// Status returns the fixed status.
func (s Static) Status() Status { return s.S }
