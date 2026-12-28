package catalog

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

func TestRedisSnapshotReply(t *testing.T) {
	for _, tc := range []struct {
		wire string
		hit  bool
		err  error
	}{
		{"$-1\r\n", false, nil},
		{"$2\r\n[]\r\n", true, nil},
		{"$262145\r\n", false, errSnapshotSize},
		{"$18446744073709551615\r\n", false, errSnapshotSize},
		{"$-2\r\n", false, errRedisReply},
		{"$2\r\n[]xx", false, errRedisReply},
		{"$2\r\n[", false, errRedisReply},
		{"$0\r\n\r\n", false, errSnapshotInvalid},
		{"-ERR synthetic\r\n", false, errRedisReply},
		{"$" + strings.Repeat("1", 8192) + "\r\n", false, errRedisReply},
	} {
		items, hit, err := readRedisSnapshot(bufio.NewReader(strings.NewReader(tc.wire)))
		if hit != tc.hit || !errors.Is(err, tc.err) || (hit && (items == nil || len(items) != 0)) || (!hit && items != nil) {
			t.Fatalf("unexpected reply result: hit=%v err=%v", hit, err)
		}
	}
}

func TestRedisSnapshotConfiguration(t *testing.T) {
	for _, addr := range []string{"localhost:6379", "192.0.2.1:6379", "127.0.0.1:0", "invalid"} {
		if _, err := NewRedisSnapshotCache(addr); err == nil {
			t.Fatalf("accepted non-loopback or invalid endpoint %q", addr)
		}
	}
	cache, err := NewRedisSnapshotCache("127.0.0.1:6379")
	if err != nil {
		t.Fatal(err)
	}
	for _, ttl := range []time.Duration{0, time.Microsecond, 5*time.Minute + time.Millisecond} {
		if err := cache.Put(context.Background(), "catalog:v1:test", nil, ttl); err == nil {
			t.Fatal("accepted invalid TTL")
		}
	}
	if _, _, err := cache.Get(context.Background(), strings.Repeat("x", 257)); err == nil {
		t.Fatal("accepted oversized key")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := cache.Get(ctx, "catalog:v1:test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read: %v", err)
	}
	if err := cache.Put(ctx, "catalog:v1:test", nil, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write: %v", err)
	}
}

// TestRedisIntegration requires a disposable local Redis instance; no production
// credentials or real data are used. Keys are unique and expire automatically.
func TestRedisIntegration(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR not set")
	}
	cache, err := NewRedisSnapshotCache(addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	key := fmt.Sprintf("catalog:v1:test:%d", time.Now().UnixNano())
	assertMiss := func(k string) {
		t.Helper()
		if items, hit, err := cache.Get(ctx, k); err != nil || hit || items != nil {
			t.Fatalf("expected miss: hit=%v err=%v", hit, err)
		}
	}
	assertMiss(key)
	want := ranking.DemoCatalog()
	if err := cache.Put(ctx, key, want, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if got, hit, err := cache.Get(ctx, key); err != nil || !hit || !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip failed: hit=%v err=%v", hit, err)
	}
	if err := cache.Put(ctx, key, nil, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if got, hit, err := cache.Get(ctx, key); err != nil || !hit || got == nil || len(got) != 0 {
		t.Fatalf("empty hit failed: hit=%v err=%v", hit, err)
	}
	if err := cache.Put(ctx, key, nil, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	expiryDeadline := time.Now().Add(3 * time.Second)
	for {
		_, hit, err := cache.Get(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if !hit {
			break
		}
		if time.Now().After(expiryDeadline) {
			t.Fatal("Redis did not expire the snapshot")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Seed a value larger than the codec budget, as an external writer could.
	if err := cache.exchange(ctx, []string{"SET", key, strings.Repeat("x", maxSnapshotBytes+1), "PX", "5000"}, func(r *bufio.Reader) error {
		line, err := redisLine(r)
		if err != nil || line != "+OK" {
			return errRedisReply
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, hit, err := cache.Get(ctx, key); !errors.Is(err, errSnapshotSize) || hit || got != nil {
		t.Fatalf("oversized reply: hit=%v err=%v", hit, err)
	}
}
