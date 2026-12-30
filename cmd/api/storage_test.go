package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStorageConfiguration(t *testing.T) {
	for _, tc := range []struct {
		mode, dsn, want string
	}{
		{"invalid-mode", "", "STORAGE_MODE must be memory or postgres"},
		{"postgres", "", "DATABASE_URL is required for PostgreSQL storage"},
		{"postgres", "postgres://%invalid-secret", "invalid PostgreSQL connection configuration"},
	} {
		handler, cleanup, err := newHandler(context.Background(), tc.mode, tc.dsn, "", false)
		if err == nil || err.Error() != tc.want || handler != nil || cleanup != nil {
			t.Fatal("invalid configuration must fail with a sanitized error and no handler")
		}
	}
}

func TestMemoryStorage(t *testing.T) {
	for _, mode := range []string{"", "memory"} {
		for _, enabled := range []bool{false, true} {
			handler, cleanup, err := newHandler(context.Background(), mode, "ignored-in-memory-mode", "", enabled)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/events", strings.NewReader(`{"event_id":"00000000-0000-4000-8000-000000000001","item_id":"btc-basics","event_type":"click"}`))
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			cleanup()
			want := http.StatusNotFound
			if enabled {
				want = http.StatusCreated
			}
			if res.Code != want {
				t.Fatalf("memory event endpoint: got %d, want %d", res.Code, want)
			}
		}
	}
}

func TestCanceledPostgresStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	handler, cleanup, err := newHandler(ctx, "postgres", "postgres://test@127.0.0.1:1/test?sslmode=disable&connect_timeout=1", "", true)
	if err == nil || err.Error() != "PostgreSQL startup connection check failed" || handler != nil || cleanup != nil {
		t.Fatal("canceled PostgreSQL startup must fail without a memory fallback")
	}
}
