package catalog

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

type snapshotCacheStub struct {
	get func(context.Context, string) ([]ranking.Item, bool, error)
	put func(context.Context, string, []ranking.Item, time.Duration) error
}

func (s snapshotCacheStub) Get(ctx context.Context, key string) ([]ranking.Item, bool, error) {
	return s.get(ctx, key)
}

func (s snapshotCacheStub) Put(ctx context.Context, key string, items []ranking.Item, ttl time.Duration) error {
	return s.put(ctx, key, items, ttl)
}

type snapshotSourceFunc func(context.Context) ([]ranking.Item, error)

func (f snapshotSourceFunc) List(ctx context.Context) ([]ranking.Item, error) { return f(ctx) }

func TestCachedCatalogReadThrough(t *testing.T) {
	items := ranking.DemoCatalog()
	var stored []ranking.Item
	hit := false
	loads, writes := 0, 0
	cache := snapshotCacheStub{
		get: func(ctx context.Context, key string) ([]ranking.Item, bool, error) {
			if _, ok := ctx.Deadline(); !ok || key != "catalog:v1:demo" {
				t.Fatal("missing cache deadline or key")
			}
			return stored, hit, nil
		},
		put: func(ctx context.Context, key string, value []ranking.Item, ttl time.Duration) error {
			if _, ok := ctx.Deadline(); !ok || key != "catalog:v1:demo" || ttl != time.Minute {
				t.Fatal("unexpected cache write settings")
			}
			writes++
			stored, hit = value, true
			return nil
		},
	}
	source := snapshotSourceFunc(func(context.Context) ([]ranking.Item, error) {
		loads++
		return clone(items), nil
	})
	c, err := NewCachedCatalog(source, cache, "catalog:v1:demo", time.Minute, 50*time.Millisecond, 10)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := c.List(ctx)
	if err != nil || !reflect.DeepEqual(first, items) {
		t.Fatalf("miss result: %v, %v", first, err)
	}
	first[0].Tags[0] = "mutated"
	second, err := c.List(ctx)
	if err != nil || !reflect.DeepEqual(second, items) {
		t.Fatalf("hit result: %v, %v", second, err)
	}
	second[0].Tags[0] = "mutated again"
	third, err := c.List(ctx)
	if err != nil || !reflect.DeepEqual(third, items) || loads != 1 || writes != 1 {
		t.Fatalf("cache isolation or call counts failed: loads=%d writes=%d err=%v", loads, writes, err)
	}
	engine, err := ranking.New(items)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ranking.NewService(c).Recommend(ctx, []string{"bitcoin"}, 2)
	if err != nil || !reflect.DeepEqual(got, engine.Recommend([]string{"bitcoin"}, 2)) {
		t.Fatalf("cached ranking differs: %v, %v", got, err)
	}
}

func TestCachedCatalogFallback(t *testing.T) {
	items := ranking.DemoCatalog()
	broken := errors.New("unavailable")
	for _, tc := range []struct {
		name  string
		items []ranking.Item
		hit   bool
		err   error
	}{
		{name: "miss"},
		{name: "read error", hit: true, items: items, err: broken},
		{name: "invalid cached item", hit: true, items: []ranking.Item{{ID: "invalid"}}},
		{name: "oversized cached snapshot", hit: true, items: append(clone(items), items[0])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loads, writes := 0, 0
			cache := snapshotCacheStub{
				get: func(context.Context, string) ([]ranking.Item, bool, error) {
					return tc.items, tc.hit, tc.err
				},
				put: func(context.Context, string, []ranking.Item, time.Duration) error {
					writes++
					return broken
				},
			}
			source := snapshotSourceFunc(func(context.Context) ([]ranking.Item, error) {
				loads++
				return clone(items), nil
			})
			c, err := NewCachedCatalog(source, cache, "catalog:v1:demo", time.Minute, time.Second, len(items))
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.List(context.Background())
			if err != nil || !reflect.DeepEqual(got, items) || loads != 1 || writes != 1 {
				t.Fatalf("fallback failed: %v, %v, loads=%d writes=%d", got, err, loads, writes)
			}
		})
	}
}

func TestCachedCatalogEmptyAndOversized(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hit   bool
		items []ranking.Item
		loads int
	}{
		{name: "empty hit", hit: true},
		{name: "large source", items: ranking.DemoCatalog(), loads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loads := 0
			cache := snapshotCacheStub{
				get: func(context.Context, string) ([]ranking.Item, bool, error) { return nil, tc.hit, nil },
				put: func(context.Context, string, []ranking.Item, time.Duration) error {
					t.Fatal("unexpected cache fill")
					return nil
				},
			}
			source := snapshotSourceFunc(func(context.Context) ([]ranking.Item, error) {
				loads++
				return tc.items, nil
			})
			c, err := NewCachedCatalog(source, cache, "catalog:v1:demo", time.Minute, time.Second, 1)
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.List(context.Background())
			if err != nil || len(got) != len(tc.items) || loads != tc.loads {
				t.Fatalf("unexpected result: %v, %v, loads=%d", got, err, loads)
			}
		})
	}
}

func TestCachedCatalogCancellationAndSourceError(t *testing.T) {
	broken := errors.New("source unavailable")
	for _, tc := range []struct {
		name    string
		cancel  bool
		wantErr error
		loads   int
	}{
		{name: "parent cancellation during read", cancel: true, wantErr: context.Canceled},
		{name: "source failure", wantErr: broken, loads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			loads := 0
			cache := snapshotCacheStub{
				get: func(context.Context, string) ([]ranking.Item, bool, error) {
					if tc.cancel {
						cancel()
					}
					return nil, false, broken
				},
				put: func(context.Context, string, []ranking.Item, time.Duration) error {
					t.Fatal("unexpected cache fill")
					return nil
				},
			}
			source := snapshotSourceFunc(func(context.Context) ([]ranking.Item, error) {
				loads++
				return nil, broken
			})
			c, err := NewCachedCatalog(source, cache, "catalog:v1:demo", time.Minute, time.Second, 10)
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.List(ctx)
			if got != nil || !errors.Is(err, tc.wantErr) || loads != tc.loads {
				t.Fatalf("unexpected result: %v, %v, loads=%d", got, err, loads)
			}
		})
	}
}

func TestCachedCatalogTimeouts(t *testing.T) {
	items := ranking.DemoCatalog()
	loads, writes := 0, 0
	cache := snapshotCacheStub{
		get: func(ctx context.Context, key string) ([]ranking.Item, bool, error) {
			<-ctx.Done()
			return nil, false, ctx.Err()
		},
		put: func(ctx context.Context, key string, items []ranking.Item, ttl time.Duration) error {
			writes++
			<-ctx.Done()
			return ctx.Err()
		},
	}
	source := snapshotSourceFunc(func(context.Context) ([]ranking.Item, error) {
		loads++
		return clone(items), nil
	})
	c, err := NewCachedCatalog(source, cache, "catalog:v1:demo", time.Minute, time.Millisecond, 10)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := c.List(ctx)
	if err != nil || !reflect.DeepEqual(got, items) || loads != 1 || writes != 1 {
		t.Fatalf("cache timeout fallback failed: %v, %v, loads=%d writes=%d", got, err, loads, writes)
	}
}
