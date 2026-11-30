package ranking

import (
	"math"
	"reflect"
	"sync"
	"testing"
)

func TestRecommend(t *testing.T) {
	e, err := New(DemoCatalog())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		interests []string
		limit     int
		first     string
		count     int
		score     float64
	}{
		{"bitcoin", []string{"bitcoin"}, 2, "btc-basics", 2, 91.5},
		{"normalized", []string{" Bitcoin ", "BITCOIN", ""}, 1, "btc-basics", 1, 91.5},
		{"cold start", nil, 10, "wallet-safety", 4, 89.38},
		{"unknown interest", []string{"unknown"}, 1, "wallet-safety", 1, 35.75},
		{"zero limit", nil, 0, "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := e.Recommend(tc.interests, tc.limit)
			if len(got) != tc.count {
				t.Fatalf("count=%d; want %d", len(got), tc.count)
			}
			if tc.count == 0 {
				return
			}
			if got[0].ID != tc.first || got[0].Score != tc.score {
				t.Fatalf("first=%+v", got[0])
			}
			for i, r := range got {
				if r.Score < 0 || r.Score > 100 {
					t.Fatalf("invalid score: %v", r)
				}
				if math.Abs(r.Score-(r.Breakdown.Interest+r.Breakdown.Popularity+r.Breakdown.Freshness)) > .00001 {
					t.Fatalf("breakdown mismatch: %v", r)
				}
				if i > 0 && got[i-1].Score < r.Score {
					t.Fatal("not sorted")
				}
			}
		})
	}
}

func TestValidationAndTieBreaking(t *testing.T) {
	for _, items := range [][]Item{
		{{ID: "a", Title: "A", Popularity: math.NaN()}},
		{{ID: "a", Title: "A", Freshness: 1.1}},
		{{ID: "a", Title: "A"}, {ID: "a", Title: "B"}},
		{{Title: "missing ID"}},
	} {
		if _, err := New(items); err == nil {
			t.Fatalf("accepted invalid items: %+v", items)
		}
	}
	e, err := New([]Item{{ID: "z", Title: "Z", Tags: []string{"GO", "go"}}, {ID: "a", Title: "A", Tags: []string{"go"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := e.Recommend([]string{"go"}, 2)
	if got[0].ID != "a" || got[0].Score != 60 || got[1].Score != 60 {
		t.Fatalf("tie: %+v", got)
	}
}

func TestConcurrentAndImmutable(t *testing.T) {
	items := DemoCatalog()
	e, err := New(items)
	if err != nil {
		t.Fatal(err)
	}
	want := e.Recommend([]string{"bitcoin"}, 4)
	items[0].ID = "changed"
	items[0].Tags[0] = "changed"
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := e.Recommend([]string{"bitcoin"}, 4); !reflect.DeepEqual(got, want) {
				t.Errorf("non-deterministic result: %v", got)
			}
		}()
	}
	wg.Wait()
}
