//go:build postgres_integration

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// This test requires a migrated disposable database with unused test IDs.
func TestPostgresHTTPStorage(t *testing.T) {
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
	const item = "go-http-storage-test-item"
	if _, err := db.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
VALUES ($1, 'Synthetic HTTP test item', ARRAY['http-storage-test'], 1, 1)`, item); err != nil {
		t.Fatal("insert synthetic test item failed")
	}
	first, closeFirst, err := newHandler(ctx, "postgres", dsn, "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFirst()
	post := func(h http.Handler, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s: got %d, want %d; body=%s", path, res.Code, want, res.Body.String())
		}
		return res
	}
	res := post(first, "/v1/recommendations", `{"interests":["http-storage-test"],"limit":1}`, http.StatusOK)
	var ranked struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &ranked); err != nil || len(ranked.Items) != 1 || ranked.Items[0].ID != item {
		t.Fatal("expected the database-only synthetic item to rank first")
	}
	const event = `{"event_id":"00000000-0000-4000-8000-000000000301","item_id":"go-http-storage-test-item","event_type":"click"}`
	post(first, "/v1/events", event, http.StatusCreated)
	closeFirst()
	second, closeSecond, err := newHandler(ctx, "postgres", dsn, "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSecond()
	post(second, "/v1/events", event, http.StatusOK)
	post(second, "/v1/events", strings.Replace(event, "click", "impression", 1), http.StatusConflict)
	missing := `{"event_id":"00000000-0000-4000-8000-000000000302","item_id":"go-http-storage-test-missing","event_type":"click"}`
	res = post(second, "/v1/events", missing, http.StatusBadRequest)
	if strings.TrimSpace(res.Body.String()) != `{"error":"invalid_event"}` {
		t.Fatal("unknown catalog item must return a sanitized client error")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM public.behavior_events WHERE item_id = $1`, item).Scan(&count); err != nil || count != 1 {
		t.Fatal("expected exactly one persisted event across handler lifetimes")
	}
	closeSecond()
	post(second, "/v1/recommendations", `{}`, http.StatusServiceUnavailable)
	post(second, "/v1/events", event, http.StatusServiceUnavailable)
}
