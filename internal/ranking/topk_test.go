package ranking

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"
)

func TestRankPagesParity(t *testing.T) {
	items := DemoCatalog()
	for i := 0; i < 1200; i++ {
		items = append(items, Item{ID: fmt.Sprintf("synthetic-%04d", i), Title: "Synthetic content", Tags: []string{" GO ", "go", ""}, Popularity: float64(i%3) / 2, Freshness: float64(i%5) / 4})
	}
	rng := rand.New(rand.NewSource(42))
	rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	for _, candidates := range [][]Item{nil, items[:4], items} {
		e, err := New(candidates)
		if err != nil {
			t.Fatal(err)
		}
		for _, interests := range [][]string{nil, {" GO ", "go", "bitcoin"}, {"unknown"}} {
			for _, limit := range []int{1, 5, 50} {
				for _, size := range []int{1, 7, 100} {
					got, err := RankPages(context.Background(), interests, limit, func(_ context.Context, visit func([]Item) error) error {
						for start := 0; start < len(candidates); start += size {
							if err := visit(candidates[start:min(start+size, len(candidates))]); err != nil {
								return err
							}
						}
						return nil
					})
					if err != nil || !reflect.DeepEqual(got, e.Recommend(interests, limit)) {
						t.Fatalf("n=%d interests=%v k=%d page=%d err=%v: ranking mismatch", len(candidates), interests, limit, size, err)
					}
				}
			}
		}
	}
}

func TestRankPagesTieBoundary(t *testing.T) {
	got, err := RankPages(context.Background(), nil, 2, func(_ context.Context, visit func([]Item) error) error {
		for _, id := range []string{"z", "y", "b", "a", "c"} {
			if err := visit([]Item{{ID: id, Title: id}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("results=%v err=%v", got, err)
	}
}

func TestRankPagesErrors(t *testing.T) {
	failure := errors.New("synthetic source failure")
	for _, scenario := range []string{"source", "invalid", "duplicate", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			got, err := RankPages(ctx, nil, 1, func(received context.Context, visit func([]Item) error) error {
				if received != ctx {
					t.Fatal("context not propagated")
				}
				if err := visit(DemoCatalog()); err != nil {
					return err
				}
				switch scenario {
				case "invalid":
					return visit([]Item{{ID: "bad", Title: "Invalid", Popularity: math.NaN()}})
				case "duplicate":
					return visit([]Item{{ID: "a", Title: "A"}, {ID: "a", Title: "B"}})
				case "cancel":
					cancel()
					return nil
				default:
					return failure
				}
			})
			if got != nil || err == nil || (scenario == "source" && !errors.Is(err, failure)) || (scenario == "cancel" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("results=%v err=%v", got, err)
			}
		})
	}
	for _, limit := range []int{0, 51} {
		if got, err := RankPages(context.Background(), nil, limit, nil); got != nil || err == nil {
			t.Fatalf("accepted invalid request: %v %v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := RankPages(ctx, nil, 1, func(context.Context, func([]Item) error) error {
		t.Fatal("canceled context reached source")
		return nil
	}); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("results=%v err=%v", got, err)
	}
}
