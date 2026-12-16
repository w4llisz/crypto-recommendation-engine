package ranking

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type pagedCatalogFunc func(context.Context, int, func([]Item) error) error

func (f pagedCatalogFunc) VisitPages(ctx context.Context, limit int, visit func([]Item) error) error {
	return f(ctx, limit, visit)
}

func TestPagedServiceParity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	items := DemoCatalog()
	engine, err := New(items)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewPagedService(pagedCatalogFunc(func(received context.Context, size int, visit func([]Item) error) error {
		if received != ctx || size != 2 {
			t.Fatal("request context or page size not propagated")
		}
		if err := visit(items[:2]); err != nil {
			return err
		}
		return visit(items[2:])
	}), 2)
	for _, interests := range [][]string{nil, {"security"}} {
		got, err := svc.Recommend(ctx, interests, 2)
		if err != nil || !reflect.DeepEqual(got, engine.Recommend(interests, 2)) {
			t.Fatalf("results=%v err=%v", got, err)
		}
	}
}

func TestPagedServiceLateFailure(t *testing.T) {
	failure := errors.New("synthetic transaction failure")
	svc := NewPagedService(pagedCatalogFunc(func(_ context.Context, _ int, visit func([]Item) error) error {
		if err := visit(DemoCatalog()); err != nil {
			return err
		}
		return failure
	}), 100)
	if got, err := svc.Recommend(context.Background(), nil, 1); got != nil || !errors.Is(err, failure) {
		t.Fatalf("results=%v err=%v", got, err)
	}
}
