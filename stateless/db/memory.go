package db

import (
	"context"
	"sync"
	"time"
)

// MemoryTable keeps events and counters in maps. It follows the same rules as
// DynamoTable, including the version check, so tests and local runs behave
// like the real table. It is safe to use from many goroutines.
type MemoryTable struct {
	delay time.Duration // added to every call, standing in for a DynamoDB round trip

	mu       sync.Mutex
	events   map[string]Event
	counters map[string]int64
}

// MemoryTable must satisfy Table.
var _ Table = (*MemoryTable)(nil)

// NewMemoryTable creates an empty table. delay is added to every call so that
// requests overlap the way they do against a real database; use 0 for none.
func NewMemoryTable(delay time.Duration) *MemoryTable {
	return &MemoryTable{
		delay:    delay,
		events:   make(map[string]Event),
		counters: make(map[string]int64),
	}
}

// GetEvent returns a copy of the saved event, so the caller can't change the
// table's copy by accident.
func (m *MemoryTable) GetEvent(ctx context.Context, id string) (Event, bool, error) {
	if err := sleep(ctx, m.delay); err != nil {
		return Event{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	ev, ok := m.events[id]
	if !ok {
		return Event{}, false, nil
	}
	return ev.clone(), true, nil
}

// PutEventIf saves ev only if the stored event still has version expected,
// or, when expected is 0, only if the event has never been saved.
func (m *MemoryTable) PutEventIf(ctx context.Context, id string, ev Event, expected int64) error {
	if err := sleep(ctx, m.delay); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	cur, saved := m.events[id]
	unchanged := (expected == 0 && !saved) || (saved && cur.Version == expected)
	if !unchanged {
		return ErrConflict
	}
	m.events[id] = ev.clone()
	return nil
}

// ResetEvent puts the event back to a full house and moves its version up by
// one, like DynamoTable.
func (m *MemoryTable) ResetEvent(ctx context.Context, id string) error {
	if err := sleep(ctx, m.delay); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	ev := NewEvent()
	ev.Version = m.events[id].Version + 1
	m.events[id] = ev
	return nil
}

// AddCounter adds 1 to the counter and returns the new value.
func (m *MemoryTable) AddCounter(ctx context.Context, id string) (int64, error) {
	if err := sleep(ctx, m.delay); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	m.counters[id]++
	return m.counters[id], nil
}

// GetCounter returns the counter's value.
func (m *MemoryTable) GetCounter(ctx context.Context, id string) (int64, error) {
	if err := sleep(ctx, m.delay); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.counters[id], nil
}
