package events

import (
	"context"
	"errors"
	"testing"
)

func TestMemoryLifecycle(t *testing.T) {
	if _, err := NewMemory(nil, 0); err == nil {
		t.Fatal("zero capacity accepted")
	}
	ids := []string{"btc-basics"}
	m, err := NewMemory(ids, 1)
	if err != nil {
		t.Fatal(err)
	}
	ids[0] = "changed"
	ctx := context.Background()
	e := Event{ID: "00000000-0000-4000-8000-000000000001", ItemID: "btc-basics", Type: Click}
	other := e
	other.ID = "00000000-0000-4000-8000-000000000002"
	unknown := other
	unknown.ItemID = "unknown"
	conflict := e
	conflict.Type = Impression
	for _, tc := range []struct {
		event Event
		want  Outcome
		err   error
	}{
		{Event{}, "", ErrInvalidEvent},
		{unknown, "", ErrInvalidEvent},
		{e, Created, nil},
		{other, "", ErrCapacity},
		{e, Duplicate, nil},
		{conflict, "", ErrConflict},
		{e, Duplicate, nil},
	} {
		got, err := m.Record(ctx, tc.event)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Fatalf("event=%+v outcome=%q error=%v; want %q, %v", tc.event, got, err, tc.want, tc.err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := m.Record(canceled, e); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: outcome=%q error=%v", got, err)
	}
}

func TestMemoryConcurrentRetries(t *testing.T) {
	m, err := NewMemory([]string{"btc-basics"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	e := Event{ID: "00000000-0000-4000-8000-000000000001", ItemID: "btc-basics", Type: Impression}
	const n = 32
	type result struct {
		outcome Outcome
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, n)
	for i := 0; i < n; i++ {
		go func() {
			<-start
			outcome, err := m.Record(context.Background(), e)
			results <- result{outcome, err}
		}()
	}
	close(start)
	created, duplicates := 0, 0
	for i := 0; i < n; i++ {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		switch r.outcome {
		case Created:
			created++
		case Duplicate:
			duplicates++
		default:
			t.Fatalf("unexpected outcome: %q", r.outcome)
		}
	}
	if created != 1 || duplicates != n-1 {
		t.Fatalf("created=%d duplicates=%d", created, duplicates)
	}
}
