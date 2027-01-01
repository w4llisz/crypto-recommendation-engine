package catalog

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// SnapshotCache stores complete synthetic catalog snapshots, never ranked results.
// Implementations must enforce TTL, own their returned data, support concurrent
// use, and honor context cancellation. A miss is distinct from an empty hit.
type SnapshotCache interface {
	Get(ctx context.Context, key string) ([]ranking.Item, bool, error)
	Put(ctx context.Context, key string, items []ranking.Item, ttl time.Duration) error
}

// CachedCatalog adds optional cache-aside retrieval to a snapshot source.
// It is not a paged catalog and must not replace unbounded paged traversal.
// A CachedCatalog must not be copied after first use.
type CachedCatalog struct {
	source   ranking.Catalog
	cache    SnapshotCache
	key      string
	ttl      time.Duration
	timeout  time.Duration
	maxItems int

	fillMu sync.Mutex
	fill   *snapshotFill

	statsMu sync.Mutex
	stats   CacheStats
}

var _ ranking.Catalog = (*CachedCatalog)(nil)

// NewCachedCatalog requires a versioned key unique to the source catalog.
// Each cache operation has its own cooperative timeout, bounded by the caller.
func NewCachedCatalog(source ranking.Catalog, cache SnapshotCache, key string, ttl, timeout time.Duration, maxItems int) (*CachedCatalog, error) {
	if source == nil || cache == nil || strings.TrimSpace(key) == "" {
		return nil, errors.New("source, cache and cache key are required")
	}
	if ttl <= 0 || ttl > 5*time.Minute || timeout <= 0 || timeout > time.Second || maxItems < 1 || maxItems > 1000 {
		return nil, errors.New("invalid snapshot cache limits")
	}
	return &CachedCatalog{source: source, cache: cache, key: key, ttl: ttl, timeout: timeout, maxItems: maxItems}, nil
}

func (c *CachedCatalog) List(ctx context.Context) ([]ranking.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	readCtx, cancelRead := context.WithTimeout(ctx, c.timeout)
	items, hit, err := c.cache.Get(readCtx, c.key)
	readErr := readCtx.Err()
	cancelRead()
	parentErr := ctx.Err()
	validHit := parentErr == nil && err == nil && readErr == nil && hit && c.cacheable(items)
	c.statsMu.Lock()
	switch {
	case parentErr != nil:
		c.stats.ReadCanceled++
	case err != nil || readErr != nil:
		c.stats.ReadErrors++
	case !hit:
		c.stats.Misses++
	case !validHit:
		c.stats.InvalidHits++
	default:
		c.stats.Hits++
	}
	c.statsMu.Unlock()
	if parentErr != nil {
		return nil, parentErr
	}
	if validHit {
		return clone(items), nil
	}

	return c.coalesceFill(ctx)
}

// snapshotFill is published through done; each waiter receives its own copy.
type snapshotFill struct {
	done  chan struct{}
	items []ranking.Item
	err   error
	retry bool
}

// Coalesce overlapping misses per decorator. The leader uses its own context;
// if it is canceled, surviving waiters may elect a new leader. No detached
// work or lock held across I/O is needed.
func (c *CachedCatalog) coalesceFill(ctx context.Context) ([]ranking.Item, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.fillMu.Lock()
		if f := c.fill; f != nil {
			c.statsMu.Lock()
			c.stats.Coalesced++
			c.statsMu.Unlock()
			c.fillMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-f.done:
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if f.retry {
					continue
				}
				if f.err != nil || f.items == nil {
					return nil, f.err
				}
				return clone(f.items), nil
			}
		}
		f := &snapshotFill{done: make(chan struct{}), err: errors.New("catalog fill interrupted")}
		c.fill = f
		c.fillMu.Unlock()
		return c.leadFill(ctx, f)
	}
}

func (c *CachedCatalog) leadFill(ctx context.Context, f *snapshotFill) ([]ranking.Item, error) {
	// Release waiters even if a source panics and the HTTP server recovers.
	defer func() {
		c.fillMu.Lock()
		c.fill = nil
		close(f.done)
		c.fillMu.Unlock()
	}()
	items, err := c.loadAndFill(ctx)
	if err == nil && items != nil {
		f.items = clone(items)
	}
	f.err = err
	f.retry = err != nil && ctx.Err() != nil
	return items, err
}

func (c *CachedCatalog) loadAndFill(ctx context.Context) ([]ranking.Item, error) {
	items, err := c.source.List(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.cacheable(items) {
		writeCtx, cancelWrite := context.WithTimeout(ctx, c.timeout)
		// A failed cache fill must not hide a successful authoritative read.
		writeErr := c.cache.Put(writeCtx, c.key, clone(items), c.ttl)
		writeContextErr := writeCtx.Err()
		cancelWrite()
		c.statsMu.Lock()
		if writeErr != nil || writeContextErr != nil {
			c.stats.WriteErrors++
		} else {
			c.stats.Writes++
		}
		c.statsMu.Unlock()
	} else {
		c.statsMu.Lock()
		c.stats.WriteSkipped++
		c.statsMu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *CachedCatalog) cacheable(items []ranking.Item) bool {
	if len(items) > c.maxItems {
		return false
	}
	_, err := ranking.New(items)
	return err == nil
}
