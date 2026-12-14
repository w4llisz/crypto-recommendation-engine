//go:build postgres_integration

package postgres_test

import (
	"context"
	"database/sql"
	"os"
	"reflect"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// Run against a migrated disposable database with unused snapshot test IDs.
func TestPostgresCatalogTraversalSnapshot(t *testing.T) {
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
	db.SetMaxOpenConns(2)
	_, err = db.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, popularity, freshness)
VALUES ('go-catalog-snapshot-test-a', 'Synthetic A', 0, 0),
       ('go-catalog-snapshot-test-z', 'Synthetic Z', 0, 0)`)
	if err != nil {
		t.Fatal("insert synthetic snapshot test items failed")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := db.ExecContext(cleanup, `DELETE FROM public.catalog_items WHERE id IN
('go-catalog-snapshot-test-a', 'go-catalog-snapshot-test-m', 'go-catalog-snapshot-test-z')`); err != nil {
			t.Error("remove synthetic snapshot test items failed")
		}
	}()
	reader, err := catalog.NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	want, err := reader.List(ctx)
	if err != nil || len(want) < 2 || want[0].ID == "go-catalog-snapshot-test-z" {
		t.Fatal("read reference catalog or establish test ordering failed")
	}
	var got []ranking.Item
	err = reader.VisitPages(ctx, 1, func(items []ranking.Item) error {
		if len(got) == 0 {
			// A separate connection commits changes after the first snapshot read.
			writer, err := db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer writer.Rollback()
			if _, err := writer.ExecContext(ctx, `UPDATE public.catalog_items SET title = 'Synthetic changed', popularity = 1
WHERE id = 'go-catalog-snapshot-test-z'`); err != nil {
				return err
			}
			if _, err := writer.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, popularity, freshness)
VALUES ('go-catalog-snapshot-test-m', 'Synthetic new', 0, 0)`); err != nil {
				return err
			}
			if err := writer.Commit(); err != nil {
				return err
			}
		}
		got = append(got, items...)
		return nil
	})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("consistent traversal: got %d items, want %d, err=%v", len(got), len(want), err)
	}
	after, err := reader.List(ctx)
	if err != nil || len(after) != len(want)+1 {
		t.Fatal("fresh snapshot did not observe committed insert")
	}
	for _, item := range after {
		if item.ID == "go-catalog-snapshot-test-z" {
			if item.Title != "Synthetic changed" || item.Popularity != 1 {
				t.Fatal("fresh snapshot did not observe committed update")
			}
			return
		}
	}
	t.Fatal("updated synthetic item missing from fresh snapshot")
}
