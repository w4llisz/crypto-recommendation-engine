package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

func recommendationBody(t *testing.T, h http.Handler) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/recommendations", strings.NewReader(`{"interests":["bitcoin"],"limit":2}`))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("recommendation status: %d", res.Code)
	}
	return res.Body.String()
}

func TestRedisRuntimeConfiguration(t *testing.T) {
	for _, tc := range []struct {
		mode, addr, want string
	}{
		{"memory", "localhost:6379", "Redis requires a literal loopback address and port"},
		{"postgres", "127.0.0.1:6379", "REDIS_ADDR is supported only in memory mode"},
	} {
		h, cleanup, err := newHandler(context.Background(), tc.mode, "", tc.addr, false)
		if err == nil || err.Error() != tc.want || h != nil || cleanup != nil {
			t.Fatal("invalid Redis configuration must fail without a handler")
		}
	}
}

func TestRedisRuntimeFallback(t *testing.T) {
	// A loopback listener that drops every connection deterministically fails
	// both cache operations without relying on an unused port or a sleep.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var connections atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); <-done })
	plain, closePlain, err := newHandler(context.Background(), "memory", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer closePlain()
	cached, closeCached, err := newHandler(context.Background(), "memory", "", listener.Addr().String(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCached()
	if got, want := recommendationBody(t, cached), recommendationBody(t, plain); got != want {
		t.Fatal("cache failure changed the authoritative recommendation")
	}
	if got := connections.Load(); got != 2 {
		t.Fatalf("expected failed read and fill connections, got %d", got)
	}
}

// TestRedisRuntimeIntegration uses the fixed demo namespace only on a disposable
// Redis service. A seeded empty hit proves the handler really reads Redis.
func TestRedisRuntimeIntegration(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cache, err := catalog.NewRedisSnapshotCache(addr)
	if err != nil {
		t.Fatal(err)
	}
	cached, closeCached, err := newHandler(ctx, "", "", addr, false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCached()
	plain, closePlain, err := newHandler(ctx, "memory", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer closePlain()
	if err := cache.Put(ctx, demoCacheKey, nil, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := recommendationBody(t, cached); got != "{\"strategy\":\"weighted-v1\",\"items\":[]}\n" {
		t.Fatal("valid empty Redis hit was not used")
	}
	if err := cache.Put(ctx, demoCacheKey, nil, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for {
		_, hit, err := cache.Get(ctx, demoCacheKey)
		if err != nil {
			t.Fatal(err)
		}
		if !hit {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	want := recommendationBody(t, plain)
	if got := recommendationBody(t, cached); got != want {
		t.Fatal("cache miss changed recommendation ranking")
	}
	if items, hit, err := cache.Get(ctx, demoCacheKey); err != nil || !hit || !reflect.DeepEqual(items, ranking.DemoCatalog()) {
		t.Fatalf("handler did not fill Redis: hit=%v err=%v", hit, err)
	}
	if got := recommendationBody(t, cached); got != want {
		t.Fatal("warm cache changed recommendation ranking")
	}
}
