package ranking

import "sort"

// IndexedEngine owns an immutable catalog and its tag postings. It is safe for
// concurrent recommendations. Build it once per consistent catalog snapshot.
type IndexedEngine struct {
	catalog  []Item
	postings map[string][]int
	baseline []int
	cold     []Result
}

// NewIndexed validates the catalog using the same rules as the full ranker.
func NewIndexed(items []Item) (*IndexedEngine, error) {
	engine, err := New(items)
	if err != nil {
		return nil, err
	}
	idx := &IndexedEngine{
		catalog:  engine.catalog,
		postings: make(map[string][]int),
		baseline: make([]int, len(engine.catalog)),
		cold:     engine.Recommend(nil, len(engine.catalog)),
	}
	base := make([]Result, len(engine.catalog))
	// Normalization removes empty tags. A nonempty set containing only the
	// empty string therefore selects personalized weights with zero overlap.
	noMatch := map[string]bool{"": true}
	for i, item := range idx.catalog {
		idx.baseline[i] = i
		base[i] = scoreItem(item, noMatch)
		for _, tag := range item.Tags {
			idx.postings[tag] = append(idx.postings[tag], i)
		}
	}
	sort.Slice(idx.baseline, func(i, j int) bool {
		return better(base[idx.baseline[i]], base[idx.baseline[j]])
	})
	return idx, nil
}

// candidateIndices includes every matching item and the top limit items by
// zero-overlap personalized score. Any excluded item is a nonmatch outranked
// by at least limit included items, even after their nonnegative interest boosts.
func (e *IndexedEngine) candidateIndices(set map[string]bool, limit int) map[int]struct{} {
	indices := make(map[int]struct{})
	for tag := range set {
		for _, i := range e.postings[tag] {
			indices[i] = struct{}{}
		}
	}
	for _, i := range e.baseline[:limit] {
		indices[i] = struct{}{}
	}
	return indices
}

// Recommend returns exactly the same ordered results as Engine.Recommend.
// Cold-start results are precomputed; personalized requests score only the
// union of matching postings and the baseline prefix, not the entire catalog.
func (e *IndexedEngine) Recommend(interests []string, limit int) []Result {
	limit = min(max(limit, 0), len(e.catalog))
	if limit == 0 {
		return []Result{}
	}
	set := interestSet(interests)
	if len(set) == 0 {
		out := make([]Result, limit)
		copy(out, e.cold[:limit])
		return out
	}
	indices := e.candidateIndices(set, limit)
	out := make([]Result, 0, len(indices))
	for i := range indices {
		out = append(out, scoreItem(e.catalog[i], set))
	}
	sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
	return out[:limit:limit]
}
