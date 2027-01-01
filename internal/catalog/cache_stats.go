package catalog

// CacheStats is a point-in-time, process-local snapshot of cumulative cache
// outcomes for one CachedCatalog. It contains no request or cache key labels.
// Reads canceled before attempting Get are not counted. Each completed Get
// is classified once; a parent cancellation observed after Get takes priority
// over other outcomes. Local cache deadlines count as read or write errors.
// WriteSkipped counts successful source loads that cannot be cached.
type CacheStats struct {
	Hits         uint64
	Misses       uint64
	InvalidHits  uint64
	ReadErrors   uint64
	ReadCanceled uint64
	Writes       uint64
	WriteErrors  uint64
	WriteSkipped uint64
	Coalesced    uint64 // Joins of an active fill, including retries after leader cancellation.
}

// Stats returns a consistent copy of the counters. Source loads and cache
// calls run outside the mutex; in-flight requests may not yet have a write
// outcome. Counters are not persisted or shared across replicas.
func (c *CachedCatalog) Stats() CacheStats {
	c.statsMu.Lock()
	defer c.statsMu.Unlock()
	return c.stats
}
