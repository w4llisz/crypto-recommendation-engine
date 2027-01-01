package catalog

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

type fillResult struct {
	items []ranking.Item
	err   error
}

func asyncList(ctx context.Context, c *CachedCatalog) <-chan fillResult {
	result := make(chan fillResult, 1)
	go func() {
		items, err := c.List(ctx)
		result <- fillResult{items, err}
	}()
	return result
}

func waitForJoin(t *testing.T, ctx context.Context, c *CachedCatalog, count uint64) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for c.Stats().Coalesced < count {
		select {
		case <-ctx.Done():
			t.Fatal("waiter did not join active fill")
		case <-ticker.C:
		}
	}
}

func receiveFill(t *testing.T, ctx context.Context, ch <-chan fillResult) fillResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-ctx.Done():
		t.Fatal("fill did not complete")
		return fillResult{}
	}
}

func TestCachedCatalogCoalescedFill(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "source error"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			items := ranking.DemoCatalog()
			broken := errors.New("source unavailable")
			started, release := make(chan struct{}, 1), make(chan struct{})
			var loads, writes atomic.Int32
			source := snapshotSourceFunc(func(ctx context.Context) ([]ranking.Item, error) {
				if loads.Add(1) == 1 {
					started <- struct{}{}
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
				}
				if fail {
					return nil, broken
				}
				return clone(items), nil
			})
			cache := snapshotCacheStub{
				get: func(context.Context, string) ([]ranking.Item, bool, error) {
					return nil, false, nil
				},
				put: func(context.Context, string, []ranking.Item, time.Duration) error {
					writes.Add(1)
					return nil
				},
			}
			c, err := NewCachedCatalog(source, cache, "catalog:v1:test", time.Minute, time.Second, 10)
			if err != nil {
				t.Fatal(err)
			}
			leader := asyncList(ctx, c)
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("source did not start")
			}
			waiterCtx, cancelWaiter := context.WithCancel(ctx)
			defer cancelWaiter()
			canceled := asyncList(waiterCtx, c)
			const followers = 8
			results := make([]<-chan fillResult, followers)
			for i := range results {
				results[i] = asyncList(ctx, c)
			}
			waitForJoin(t, ctx, c, followers+1)
			cancelWaiter()
			if got := receiveFill(t, ctx, canceled); !errors.Is(got.err, context.Canceled) {
				t.Fatalf("canceled waiter: %v", got.err)
			}
			close(release)
			first := receiveFill(t, ctx, leader)
			if fail {
				if !errors.Is(first.err, broken) {
					t.Fatalf("leader error: %v", first.err)
				}
			} else {
				if first.err != nil || !reflect.DeepEqual(first.items, items) {
					t.Fatalf("leader result: %v", first)
				}
				first.items[0].Tags[0] = "changed"
			}
			for _, ch := range results {
				r := receiveFill(t, ctx, ch)
				if fail {
					if !errors.Is(r.err, broken) || r.items != nil {
						t.Fatalf("shared source error: %v", r)
					}
				} else {
					if r.err != nil || !reflect.DeepEqual(r.items, items) {
						t.Fatalf("shared result or isolation: %v", r)
					}
					r.items[0].Tags[0] = "changed"
				}
			}
			wantWrites := int32(1)
			if fail {
				wantWrites = 0
			}
			if loads.Load() != 1 || writes.Load() != wantWrites {
				t.Fatalf("loads=%d writes=%d", loads.Load(), writes.Load())
			}
			// A completed flight must not memoize failures or results.
			_, err = c.List(ctx)
			if loads.Load() != 2 || (fail && !errors.Is(err, broken)) || (!fail && err != nil) {
				t.Fatalf("subsequent miss: loads=%d err=%v", loads.Load(), err)
			}
		})
	}
}

func TestCachedCatalogCanceledLeader(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	leaderCtx, cancelLeader := context.WithCancel(ctx)
	defer cancelLeader()
	started := make(chan struct{})
	var loads atomic.Int32
	items := ranking.DemoCatalog()
	source := snapshotSourceFunc(func(ctx context.Context) ([]ranking.Item, error) {
		if loads.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return clone(items), nil
	})
	cache := snapshotCacheStub{
		get: func(context.Context, string) ([]ranking.Item, bool, error) {
			return nil, false, nil
		},
		put: func(context.Context, string, []ranking.Item, time.Duration) error {
			return nil
		},
	}
	c, err := NewCachedCatalog(source, cache, "catalog:v1:test", time.Minute, time.Second, 10)
	if err != nil {
		t.Fatal(err)
	}
	leader := asyncList(leaderCtx, c)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("source did not start")
	}
	follower := asyncList(ctx, c)
	waitForJoin(t, ctx, c, 1)
	cancelLeader()
	if r := receiveFill(t, ctx, leader); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("leader cancellation: %v", r.err)
	}
	if r := receiveFill(t, ctx, follower); r.err != nil || !reflect.DeepEqual(r.items, items) {
		t.Fatalf("follower retry: %v", r)
	}
	if loads.Load() != 2 || c.Stats().Writes != 1 {
		t.Fatalf("loads=%d stats=%+v", loads.Load(), c.Stats())
	}
}
