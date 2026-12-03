package ranking

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type catalogFunc func(context.Context) ([]Item, error)

func (f catalogFunc) List(ctx context.Context) ([]Item, error) { return f(ctx) }

func TestServiceUsesCurrentSnapshot(t *testing.T) {
	items := DemoCatalog()
	calls := 0
	svc := NewService(catalogFunc(func(ctx context.Context) ([]Item, error) {
		calls++
		return items, nil
	}))
	ctx := context.Background()
	engine, err := New(items)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Recommend(ctx, []string{"bitcoin"}, 2)
	if err != nil || !reflect.DeepEqual(got, engine.Recommend([]string{"bitcoin"}, 2)) {
		t.Fatalf("results=%v err=%v", got, err)
	}
	items = []Item{{ID: "new", Title: "New synthetic content", Tags: []string{"bitcoin"}}}
	got, err = svc.Recommend(ctx, []string{"bitcoin"}, 2)
	if err != nil || len(got) != 1 || got[0].ID != "new" || calls != 2 {
		t.Fatalf("results=%v err=%v calls=%d", got, err, calls)
	}
	items = nil
	got, err = svc.Recommend(ctx, nil, 2)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty results=%v err=%v", got, err)
	}
}

func TestServiceErrors(t *testing.T) {
	backendErr := errors.New("backend unavailable")
	svc := NewService(catalogFunc(func(context.Context) ([]Item, error) {
		return nil, backendErr
	}))
	if got, err := svc.Recommend(context.Background(), nil, 1); got != nil || !errors.Is(err, backendErr) {
		t.Fatalf("results=%v err=%v", got, err)
	}
	svc = NewService(catalogFunc(func(context.Context) ([]Item, error) {
		return []Item{{ID: "invalid"}}, nil
	}))
	if got, err := svc.Recommend(context.Background(), nil, 1); got != nil || err == nil {
		t.Fatalf("invalid catalog results=%v err=%v", got, err)
	}
}

func TestServiceCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	svc := NewService(catalogFunc(func(context.Context) ([]Item, error) {
		t.Fatal("canceled context reached repository")
		return nil, nil
	}))
	cancel()
	if got, err := svc.Recommend(ctx, nil, 1); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("results=%v err=%v", got, err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	svc = NewService(catalogFunc(func(received context.Context) ([]Item, error) {
		if received != ctx {
			t.Fatal("request context was not propagated")
		}
		cancel()
		return DemoCatalog(), nil
	}))
	if got, err := svc.Recommend(ctx, nil, 1); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("results=%v err=%v", got, err)
	}
}
