package catalog

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

func TestMemorySnapshots(t *testing.T) {
	items := ranking.DemoCatalog()
	want := ranking.DemoCatalog()
	repo := NewMemory(items)
	items[0].Title = "changed input"
	items[0].Tags[0] = "changed input tag"
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := repo.List(context.Background())
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("snapshot=%v err=%v", got, err)
				return
			}
			got[0].Title = "changed output"
			got[0].Tags[0] = "changed output tag"
		}()
	}
	wg.Wait()
	got, err := repo.List(context.Background())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot=%v err=%v", got, err)
	}
}

func TestMemoryCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := NewMemory(nil).List(ctx); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("snapshot=%v err=%v", got, err)
	}
}
