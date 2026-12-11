//go:build postgres_integration

package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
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
	if err := remove(); err != nil {
		t.Fatal("remove synthetic limit test items failed")
	}
	after, err := reader.List(ctx)
	if err != nil || len(after) != len(before) {
		t.Fatalf("snapshot after cleanup: len=%d want=%d err=%v", len(after), len(before), err)
	}
}
