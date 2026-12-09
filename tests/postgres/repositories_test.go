//go:build postgres_integration

package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/events"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// Run against an already migrated, disposable database with unused test IDs.
func TestPostgresRepositories(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("POSTGRES_TEST_DATABASE_URL is required for integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("open PostgreSQL test pool failed")
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	if err := db.PingContext(ctx); err != nil {
		t.Fatal("ping PostgreSQL test database failed")
	}

	want := ranking.Item{ID: "go-repository-test-item", Title: "Synthetic Go repository target", Tags: []string{"bitcoin", "beginner"}, Popularity: 0.75, Freshness: 0.5}
	_, err = db.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
VALUES ($1, $2, $3, $4, $5)`, want.ID, want.Title, pq.Array(want.Tags), want.Popularity, want.Freshness)
	if err != nil {
		t.Fatalf("insert synthetic catalog item: %v", err)
	}
	reader, err := catalog.NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	items, err := reader.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range items {
		if item.ID == want.ID {
			found = true
			if !reflect.DeepEqual(item, want) {
				t.Fatalf("catalog item = %+v, want %+v", item, want)
			}
		}
	}
	if !found {
		t.Fatal("synthetic catalog item not returned")
	}

	writer, err := events.NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	event := events.Event{ID: "00000000-0000-4000-8000-000000000201", ItemID: want.ID, Type: events.Impression}
	const workers = 12
	type result struct {
		outcome events.Outcome
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, workers)
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			outcome, err := writer.Record(ctx, event)
			results <- result{outcome, err}
		}()
	}
	close(start)
	created, duplicates := 0, 0
	for i := 0; i < workers; i++ {
		r := <-results
		if r.err != nil {
			t.Errorf("concurrent record: %v", r.err)
			continue
		}
		switch r.outcome {
		case events.Created:
			created++
		case events.Duplicate:
			duplicates++
		default:
			t.Errorf("unexpected outcome %q", r.outcome)
		}
	}
	if created != 1 || duplicates != workers-1 {
		t.Fatalf("created=%d duplicates=%d, want 1 and %d", created, duplicates, workers-1)
	}

	var original time.Time
	if err := db.QueryRowContext(ctx, `SELECT received_at FROM public.behavior_events WHERE event_id = $1::uuid`, event.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	// A new repository instance must recognize an earlier committed event.
	second, err := events.NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	if outcome, err := second.Record(ctx, event); err != nil || outcome != events.Duplicate {
		t.Fatalf("retry: outcome=%q err=%v", outcome, err)
	}
	conflict := event
	conflict.Type = events.Click
	if _, err := second.Record(ctx, conflict); !errors.Is(err, events.ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	var count int
	var itemID, eventType string
	var received time.Time
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM public.behavior_events WHERE item_id = $1`, want.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT item_id, event_type, received_at FROM public.behavior_events WHERE event_id = $1::uuid`, event.ID).Scan(&itemID, &eventType, &received); err != nil {
		t.Fatal(err)
	}
	if count != 1 || itemID != event.ItemID || eventType != event.Type || !received.Equal(original) {
		t.Fatal("retry or conflict changed the stored event")
	}

	missing := events.Event{ID: "00000000-0000-4000-8000-000000000202", ItemID: "go-repository-test-missing", Type: events.Click}
	_, err = writer.Record(ctx, missing)
	var pgErr *pq.Error
	if !errors.As(err, &pgErr) || string(pgErr.Code) != "23503" {
		t.Fatalf("missing item: expected foreign key violation, got %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM public.behavior_events WHERE event_id = $1::uuid`, missing.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed insert left rows: count=%d err=%v", count, err)
	}
}
