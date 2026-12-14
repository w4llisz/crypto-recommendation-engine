package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// MaxPageSize bounds the number of items returned by Page.
const MaxPageSize = 100

// ErrInvalidPage indicates an unsupported page size or cursor.
var ErrInvalidPage = errors.New("invalid catalog page parameters")

const catalogAfterQuery = `SELECT id, title, array_to_json(tags)::text, popularity, freshness
FROM public.catalog_items WHERE id > $1 ORDER BY id LIMIT $2`

// Page returns items in database primary-key order, strictly after afterID.
// An empty afterID starts at the beginning; an empty nextID means no more
// items were observed in this query. Separate calls are not a shared snapshot.
// Do not use a single page as the complete candidate set for ranking.
func (p *Postgres) Page(ctx context.Context, afterID string, limit int) (items []ranking.Item, nextID string, err error) {
	return readPage(ctx, p.db, afterID, limit)
}

type pageQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readPage(ctx context.Context, q pageQueryer, afterID string, limit int) (items []ranking.Item, nextID string, err error) {
	if limit < 1 || limit > MaxPageSize || !utf8.ValidString(afterID) || strings.ContainsRune(afterID, 0) {
		return nil, "", ErrInvalidPage
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	var rows *sql.Rows
	if afterID == "" {
		rows, err = q.QueryContext(ctx, catalogQuery, limit+1)
	} else {
		rows, err = q.QueryContext(ctx, catalogAfterQuery, afterID, limit+1)
	}
	if err != nil {
		return nil, "", fmt.Errorf("query catalog page: %w", err)
	}
	defer rows.Close()

	items = make([]ranking.Item, 0, limit+1)
	for rows.Next() {
		if len(items) == limit+1 {
			return nil, "", errors.New("catalog page exceeded query limit")
		}
		item, err := scanCatalogItem(rows)
		if err != nil {
			return nil, "", err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("iterate catalog page: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if len(items) > limit {
		nextID = items[limit-1].ID
		// The lookahead item belongs to the next page, not this one.
		items[limit] = ranking.Item{}
		items = items[:limit:limit]
	}
	return items, nextID, nil
}
