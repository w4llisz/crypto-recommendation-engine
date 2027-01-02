package ranking

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
)

func TestIndexedRankingParity(t *testing.T) {
	items := make([]Item, 1204)
	for i := range items {
		items[i] = Item{
			ID: fmt.Sprintf("synthetic-%04d", i), Title: "Synthetic content",
			Tags:       []string{fmt.Sprintf("tag-%d", i%31), " COMMON ", "common"},
			Popularity: float64(i%7) / 6, Freshness: float64(i%5) / 4,
		}
	}
	full, err := New(items)
	if err != nil {
		t.Fatal(err)
	}
	indexed, err := NewIndexed(items)
	if err != nil {
		t.Fatal(err)
	}
	for _, interests := range [][]string{nil, {" "}, {"unknown"}, {" TAG-1 ", "tag-1"}, {"tag-2", "tag-3", "unknown"}, {"common"}} {
		for _, limit := range []int{-1, 0, 1, 10, 50, 1204, 2000} {
			if got, want := indexed.Recommend(interests, limit), full.Recommend(interests, limit); !reflect.DeepEqual(got, want) {
				t.Fatalf("ranking mismatch for %v limit %d", interests, limit)
			}
		}
	}
	if got := len(indexed.candidateIndices(interestSet([]string{"tag-1"}), 10)); got > 49 || got < 10 {
		t.Fatalf("sparse query candidate count = %d, want 10..49", got)
	}
	if got := len(indexed.candidateIndices(interestSet([]string{"unknown"}), 10)); got != 10 {
		t.Fatalf("unknown tag candidate count = %d, want 10", got)
	}
}

func TestIndexedRankingKeepsNonmatchesAndTies(t *testing.T) {
	items := []Item{
		{ID: "c", Title: "Matching", Tags: []string{"rare"}},
		{ID: "b", Title: "Nonmatching", Popularity: 1, Freshness: 1},
		{ID: "a", Title: "Nonmatching", Popularity: 1, Freshness: 1},
	}
	idx, err := NewIndexed(items)
	if err != nil {
		t.Fatal(err)
	}
	interests := []string{"rare", "other-1", "other-2"}
	got := idx.Recommend(interests, 2)
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("zero-overlap winners and tie order were lost: %+v", got)
	}
	if _, err := NewIndexed(append(items, items[0])); err == nil {
		t.Fatal("duplicate identity was accepted")
	}
	empty, err := NewIndexed(nil)
	if err != nil || len(empty.Recommend(interests, 2)) != 0 {
		t.Fatalf("empty catalog: %v", err)
	}
}

func TestIndexedRankingConcurrentIsolation(t *testing.T) {
	items := DemoCatalog()
	idx, err := NewIndexed(items)
	if err != nil {
		t.Fatal(err)
	}
	interests := []string{"bitcoin"}
	want := idx.Recommend(interests, 2)
	cold := idx.Recommend(nil, 2)
	items[0].Tags[0] = "changed"
	items[0].Title = "changed"
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := idx.Recommend(interests, 2)
			if !reflect.DeepEqual(got, want) {
				t.Error("personalized results changed")
			}
			got[0].Title = "modified"
			gotCold := idx.Recommend(nil, 2)
			if !reflect.DeepEqual(gotCold, cold) {
				t.Error("cold results changed")
			}
			gotCold[0].Title = "modified"
		}()
	}
	wg.Wait()
}
