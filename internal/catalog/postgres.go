package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// Postgres reads candidate snapshots through a caller-owned database/sql pool.
// The caller is responsible for configuring and closing the pool.
type Postgres struct {
	db *sql.DB
}

var _ ranking.Catalog = (*Postgres)(nil)

const catalogQuery = `SELECT id, title, array_to_json(tags)::text, popularity, freshness
FROM public.catalog_items ORDER BY id`

func NewPostgres(db *sql.DB) (*Postgres, error) {
	if db == nil {
		return nil, errors.New("catalog database pool is required")
	}
	return &Postgres{db: db}, nil
}

func (p *Postgres) List(ctx context.Context) ([]ranking.Item, error) {
	rows, err := p.db.QueryContext(ctx, catalogQuery)
	if err != nil {
		return nil, fmt.Errorf("query catalog: %w", err)
	}
	defer rows.Close()

	items := make([]ranking.Item, 0)
	for rows.Next() {
		var item ranking.Item
		var tagsJSON string
		if err := rows.Scan(&item.ID, &item.Title, &tagsJSON, &item.Popularity, &item.Freshness); err != nil {
			return nil, fmt.Errorf("scan catalog row: %w", err)
		}
		// JSON avoids coupling the repository to a driver's array decoder.
		var tags []*string
		if err := json.Unmarshal([]byte(tagsJSON), &tags); err != nil {
			return nil, fmt.Errorf("decode catalog tags: %w", err)
		}
		if tags == nil {
			return nil, errors.New("catalog tags must be an array")
		}
		item.Tags = make([]string, 0, len(tags))
		for _, tag := range tags {
			if tag == nil {
				return nil, errors.New("catalog tags must not contain null elements")
			}
			item.Tags = append(item.Tags, *tag)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate catalog rows: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
