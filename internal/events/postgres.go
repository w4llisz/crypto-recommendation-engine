// Package events stores synthetic recommendation behavior events.
package events

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	Impression = "impression"
	Click      = "click"
)

type Event struct {
	ID     string
	ItemID string
	Type   string
}

type Outcome string

const (
	Created   Outcome = "created"
	Duplicate Outcome = "duplicate"
)

var (
	ErrInvalidEvent = errors.New("invalid synthetic event")
	ErrConflict     = errors.New("event ID already used for a different payload")
	uuidPattern     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

func (e Event) valid() bool {
	return uuidPattern.MatchString(e.ID) && e.ItemID != "" &&
		strings.TrimSpace(e.ItemID) == e.ItemID && utf8.ValidString(e.ItemID) &&
		!strings.ContainsRune(e.ItemID, 0) && (e.Type == Impression || e.Type == Click)
}

// Postgres writes events through a caller-owned database/sql pool.
type Postgres struct {
	db *sql.DB
}

func NewPostgres(db *sql.DB) (*Postgres, error) {
	if db == nil {
		return nil, errors.New("event database pool is required")
	}
	return &Postgres{db: db}, nil
}

const insertEvent = `INSERT INTO public.behavior_events (event_id, item_id, event_type)
VALUES ($1::uuid, $2, $3) ON CONFLICT (event_id) DO NOTHING`

const selectEvent = `SELECT item_id, event_type FROM public.behavior_events
WHERE event_id = $1::uuid FOR SHARE`

// Record preserves the first payload for an ID. A successful identical retry
// returns Duplicate; a different payload returns ErrConflict without updating it.
func (p *Postgres) Record(ctx context.Context, event Event) (Outcome, error) {
	if !event.valid() {
		return "", ErrInvalidEvent
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A separate statement at READ COMMITTED sees a concurrent winner after
	// ON CONFLICT waits for it; a single statement may use an older snapshot.
	tx, err := p.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return "", fmt.Errorf("begin event transaction: %w", err)
	}
	defer tx.Rollback()

	result, err := tx.ExecContext(ctx, insertEvent, event.ID, event.ItemID, event.Type)
	if err != nil {
		return "", fmt.Errorf("insert event: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("count inserted events: %w", err)
	}
	var outcome Outcome
	switch count {
	case 1:
		outcome = Created
	case 0:
		var itemID, eventType string
		if err := tx.QueryRowContext(ctx, selectEvent, event.ID).Scan(&itemID, &eventType); err != nil {
			return "", fmt.Errorf("read existing event: %w", err)
		}
		if itemID != event.ItemID || eventType != event.Type {
			return "", ErrConflict
		}
		outcome = Duplicate
	default:
		return "", errors.New("unexpected inserted event count")
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit event transaction: %w", err)
	}
	return outcome, nil
}
