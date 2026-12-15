package ranking

import (
	"container/heap"
	"context"
	"fmt"
	"sort"
)

// RankPages returns the global top limit results from a consistent snapshot.
// The source must visit bounded pages synchronously, with globally unique IDs,
// and propagate visitor errors. Each page is validated, but cross-page duplicate
// detection is the source's responsibility (for example, a database primary key).
// Results are provisional until the source succeeds. The heap retains at most
// limit results; page validation also needs memory proportional to one page.
func RankPages(ctx context.Context, interests []string, limit int, source func(context.Context, func([]Item) error) error) ([]Result, error) {
	if limit < 1 || limit > 50 || source == nil {
		return nil, fmt.Errorf("invalid paged ranking limit or source")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	set := interestSet(interests)
	best := make(resultHeap, 0, limit)
	err := source(ctx, func(items []Item) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := New(items)
		if err != nil {
			return fmt.Errorf("validate catalog page: %w", err)
		}
		for _, item := range page.catalog {
			if err := ctx.Err(); err != nil {
				return err
			}
			r := scoreItem(item, set)
			if len(best) < limit {
				heap.Push(&best, r)
			} else if better(r, best[0]) {
				best[0] = r
				heap.Fix(&best, 0)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("rank catalog pages: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(best, func(i, j int) bool { return better(best[i], best[j]) })
	return []Result(best), nil
}

// The worst retained result is at the root, including the reverse ID tie-break.
type resultHeap []Result

func (h resultHeap) Len() int           { return len(h) }
func (h resultHeap) Less(i, j int) bool { return better(h[j], h[i]) }
func (h resultHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *resultHeap) Push(x any)        { *h = append(*h, x.(Result)) }
func (h *resultHeap) Pop() any {
	old := *h
	n := len(old) - 1
	x := old[n]
	old[n] = Result{}
	*h = old[:n]
	return x
}
