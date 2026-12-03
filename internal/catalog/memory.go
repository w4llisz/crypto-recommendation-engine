// Package catalog implements candidate storage adapters.
package catalog

import (
	"context"
	"slices"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// Memory owns immutable synthetic data and returns independent snapshots.
type Memory struct {
	items []ranking.Item
}

var _ ranking.Catalog = (*Memory)(nil)

func NewMemory(items []ranking.Item) *Memory {
	return &Memory{items: clone(items)}
}

func (m *Memory) List(ctx context.Context) ([]ranking.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return clone(m.items), nil
}

func clone(items []ranking.Item) []ranking.Item {
	out := make([]ranking.Item, len(items))
	for i, item := range items {
		item.Tags = slices.Clone(item.Tags)
		out[i] = item
	}
	return out
}
