package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// VisitPages traverses a single PostgreSQL snapshot in primary-key order.
// The context must have a deadline. The synchronous visitor must return promptly,
// must not retain unbounded data, and must not publish results until this method
// succeeds. An error can occur after earlier pages have been visited.
func (p *Postgres) VisitPages(ctx context.Context, limit int, visit func([]ranking.Item) error) error {
	if limit < 1 || limit > MaxPageSize || visit == nil {
		return ErrInvalidPage
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("catalog traversal requires a context deadline")
	}
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin catalog traversal: %w", err)
	}
	defer tx.Rollback()

	cursor := ""
	for {
		items, next, err := readPage(ctx, tx, cursor, limit)
		if err != nil {
			return err
		}
		if next != "" && next == cursor {
			return errors.New("catalog traversal cursor did not advance")
		}
		if len(items) > 0 {
			if err := visit(items); err != nil {
				return fmt.Errorf("visit catalog page: %w", err)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit catalog traversal: %w", err)
	}
	return nil
}
