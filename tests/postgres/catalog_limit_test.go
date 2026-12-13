//go:build postgres_integration

package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
)

// Run against a migrated, disposable database with unused catalog-limit test IDs.
func TestPostgresCatalogLimit(t *testing.T) {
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
	reader, err := catalog.NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	before, err := reader.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, popularity, freshness)
SELECT 'go-catalog-limit-test-' || n, 'Synthetic limit test item', 0, 0
FROM generate_series(1, 1001) AS series(n)`)
	if err != nil {
		t.Fatal("insert synthetic limit test items failed")
	}
	remove := func() error {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, err := db.ExecContext(cleanupCtx, `DELETE FROM public.catalog_items
WHERE id IN (SELECT 'go-catalog-limit-test-' || n FROM generate_series(1, 1001) AS series(n))`)
		return err
	}
	defer func() {
		if err := remove(); err != nil {
			t.Error("remove synthetic limit test items failed")
		}
	}()
	if got, err := reader.List(ctx); got != nil || !errors.Is(err, catalog.ErrCatalogTooLarge) {
		t.Fatalf("oversized snapshot: len=%d err=%v", len(got), err)
	}
	verifyCatalogPages(t, ctx, db, reader, len(before)+1001)
	if err := remove(); err != nil {
		t.Fatal("remove synthetic limit test items failed")
	}
	after, err := reader.List(ctx)
	if err != nil || len(after) != len(before) {
		t.Fatalf("snapshot after cleanup: len=%d want=%d err=%v", len(after), len(before), err)
	}
}

// Compare keyset traversal against a single ordered query on an unchanged catalog.
func verifyCatalogPages(t *testing.T, ctx context.Context, db *sql.DB, reader *catalog.Postgres, count int) {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT id FROM public.catalog_items ORDER BY id`)
	if err != nil {
		t.Fatal("read reference catalog IDs failed")
	}
	defer rows.Close()
	want := make([]string, 0, count)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal("scan reference catalog ID failed")
		}
		want = append(want, id)
	}
	if err := rows.Err(); err != nil || len(want) != count {
		t.Fatal("unexpected reference catalog size or iteration failure")
	}
	got := make([]string, 0, count)
	cursor := ""
	for {
		items, next, err := reader.Page(ctx, cursor, catalog.MaxPageSize)
		if err != nil || len(items) > catalog.MaxPageSize {
			t.Fatal("read bounded catalog page failed")
		}
		for _, item := range items {
			got = append(got, item.ID)
		}
		if len(got) > count {
			t.Fatal("page traversal exceeded catalog size")
		}
		if next == "" {
			break
		}
		if len(items) != catalog.MaxPageSize || next == cursor || next != items[len(items)-1].ID {
			t.Fatal("invalid continuation cursor")
		}
		cursor = next
	}
	if !slices.Equal(got, want) {
		t.Fatal("page traversal skipped, duplicated, or reordered catalog IDs")
	}
}
