//go:build postgres_integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// Run only against a migrated disposable database with unused fixture IDs.
func TestPostgresHTTPPagedRanking(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("POSTGRES_TEST_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("open test database failed")
	}
	defer db.Close()
	reader, err := catalog.NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	items, err := reader.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const winner = "zz-paged-http-test-winner"
	_, err = db.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
SELECT 'zz-paged-http-test-' || n, 'Synthetic paged item', ARRAY['paged-http-test'], 0, 0
FROM generate_series(1, 1001) AS series(n)
UNION ALL SELECT 'zz-paged-http-test-winner', 'Synthetic winner', ARRAY['paged-http-test'], 1, 1`)
	if err != nil {
		t.Fatal("insert paged ranking fixtures failed")
	}
	defer func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := db.ExecContext(cleanupCtx, `DELETE FROM public.catalog_items WHERE id = $1 OR id IN
(SELECT 'zz-paged-http-test-' || n FROM generate_series(1, 1001) AS series(n))`, winner); err != nil {
			t.Error("remove paged ranking fixtures failed")
		}
	}()
	for i := 1; i <= 1001; i++ {
		items = append(items, ranking.Item{ID: fmt.Sprintf("zz-paged-http-test-%d", i), Title: "Synthetic paged item", Tags: []string{"paged-http-test"}})
	}
	items = append(items, ranking.Item{ID: winner, Title: "Synthetic winner", Tags: []string{"paged-http-test"}, Popularity: 1, Freshness: 1})
	engine, err := ranking.New(items)
	if err != nil {
		t.Fatal(err)
	}
	handler, cleanup, err := newHandler(ctx, "postgres", dsn, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	for _, interests := range [][]string{nil, {"paged-http-test"}} {
		body, err := json.Marshal(struct {
			Interests []string `json:"interests"`
			Limit     int      `json:"limit"`
		}{interests, 50})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/recommendations", strings.NewReader(string(body))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		var got struct {
			Strategy string           `json:"strategy"`
			Items    []ranking.Result `json:"items"`
		}
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &got) != nil || got.Strategy != "weighted-v1" || !reflect.DeepEqual(got.Items, engine.Recommend(interests, 50)) {
			t.Fatalf("paged HTTP ranking differs from full sort: status=%d", res.Code)
		}
		if len(interests) > 0 && got.Items[0].ID != winner {
			t.Fatal("expected winner beyond the first page")
		}
	}
}
