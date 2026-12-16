package ranking

import "context"

// PagedCatalog visits bounded pages synchronously in a consistent snapshot.
// It must honor cancellation, guarantee unique IDs and propagate visitor errors.
type PagedCatalog interface {
	VisitPages(ctx context.Context, limit int, visit func([]Item) error) error
}

// PagedService ranks a complete catalog without retaining a full snapshot.
type PagedService struct {
	catalog  PagedCatalog
	pageSize int
}

func NewPagedService(catalog PagedCatalog, pageSize int) *PagedService {
	return &PagedService{catalog: catalog, pageSize: pageSize}
}

func (s *PagedService) Recommend(ctx context.Context, interests []string, limit int) ([]Result, error) {
	return RankPages(ctx, interests, limit, func(ctx context.Context, visit func([]Item) error) error {
		return s.catalog.VisitPages(ctx, s.pageSize, visit)
	})
}
