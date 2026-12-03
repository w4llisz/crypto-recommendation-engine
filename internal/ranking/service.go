package ranking

import (
	"context"
	"fmt"
)

// Catalog supplies a consistent snapshot of candidate items. Implementations
// must be safe for concurrent calls and honor context cancellation.
type Catalog interface {
	List(ctx context.Context) ([]Item, error)
}

// Service loads candidates through a repository before applying the pure ranker.
type Service struct {
	catalog Catalog
}

func NewService(catalog Catalog) *Service {
	return &Service{catalog: catalog}
}

func (s *Service) Recommend(ctx context.Context, interests []string, limit int) ([]Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items, err := s.catalog.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("load catalog: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	engine, err := New(items)
	if err != nil {
		return nil, fmt.Errorf("validate catalog: %w", err)
	}
	results := engine.Recommend(interests, limit)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}
