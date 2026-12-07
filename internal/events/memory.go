package events

import (
	"context"
	"errors"
	"sync"
)

var ErrCapacity = errors.New("synthetic event store is full")

// Memory is a bounded, process-local event store for synthetic demonstrations.
// It preserves existing event IDs until the process exits; it never evicts them.
type Memory struct {
	mu       sync.Mutex
	allowed  map[string]struct{}
	recorded map[string]Event
	capacity int
}

func NewMemory(itemIDs []string, capacity int) (*Memory, error) {
	if capacity <= 0 {
		return nil, errors.New("positive event capacity is required")
	}
	allowed := make(map[string]struct{}, len(itemIDs))
	for _, id := range itemIDs {
		allowed[id] = struct{}{}
	}
	return &Memory{allowed: allowed, recorded: make(map[string]Event), capacity: capacity}, nil
}

func (m *Memory) Record(ctx context.Context, event Event) (Outcome, error) {
	if !event.valid() {
		return "", ErrInvalidEvent
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if existing, ok := m.recorded[event.ID]; ok {
		if existing != event {
			return "", ErrConflict
		}
		return Duplicate, nil
	}
	if _, ok := m.allowed[event.ItemID]; !ok {
		return "", ErrInvalidEvent
	}
	if len(m.recorded) >= m.capacity {
		return "", ErrCapacity
	}
	m.recorded[event.ID] = event
	return Created, nil
}
