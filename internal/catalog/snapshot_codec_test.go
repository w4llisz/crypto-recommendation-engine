package catalog

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

func TestSnapshotCodecRoundTrip(t *testing.T) {
	items := ranking.DemoCatalog()
	items[0].Title = "Synthetic 日本語 <example>"
	payload, err := encodeSnapshot(items)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeSnapshot(payload)
	if err != nil || !reflect.DeepEqual(got, items) {
		t.Fatalf("round trip mismatch: %v", err)
	}
	got[0].Tags[0] = "changed"
	again, err := decodeSnapshot(payload)
	if err != nil || !reflect.DeepEqual(again, items) {
		t.Fatal("decoded snapshots share mutable data")
	}
	payload, err = encodeSnapshot(nil)
	if err != nil || string(payload) != "[]" {
		t.Fatalf("empty encoding: %q, %v", payload, err)
	}
	got, err = decodeSnapshot(payload)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty hit: %v, %v", got, err)
	}
}

func TestSnapshotCodecByteBoundary(t *testing.T) {
	items := []ranking.Item{{ID: "test", Title: "x"}}
	base, err := encodeSnapshot(items)
	if err != nil {
		t.Fatal(err)
	}
	items[0].Title = strings.Repeat("x", maxSnapshotBytes-len(base)+1)
	payload, err := encodeSnapshot(items)
	if err != nil || len(payload) != maxSnapshotBytes {
		t.Fatalf("exact byte limit: %d, %v", len(payload), err)
	}
	if _, err := decodeSnapshot(payload); err != nil {
		t.Fatal(err)
	}
	items[0].Title += "x"
	if _, err := encodeSnapshot(items); !errors.Is(err, errSnapshotSize) {
		t.Fatalf("encode over limit: %v", err)
	}
	if _, err := decodeSnapshot(append(payload, ' ')); !errors.Is(err, errSnapshotSize) {
		t.Fatalf("decode over limit: %v", err)
	}
	items[0].Title = strings.Repeat("<", maxSnapshotBytes/3)
	if _, err := encodeSnapshot(items); !errors.Is(err, errSnapshotSize) {
		t.Fatalf("escaped payload over limit: %v", err)
	}
	items[0].Title = "x"
	items[0].Tags = make([]string, maxSnapshotBytes/2+1)
	if _, err := encodeSnapshot(items); !errors.Is(err, errSnapshotSize) {
		t.Fatalf("empty tag overhead: %v", err)
	}
}

func TestSnapshotCodecRejectsInvalid(t *testing.T) {
	for _, payload := range [][]byte{
		nil, []byte("null"), []byte("{}"), []byte("[] []"), []byte("[null]"),
		[]byte(`[ {"id":"x","title":"x","popularity":2} ]`),
		[]byte(`[ {"id":"x","title":"x","extra":true} ]`),
		[]byte{0xff},
	} {
		if _, err := decodeSnapshot(payload); !errors.Is(err, errSnapshotInvalid) {
			t.Fatalf("invalid payload accepted: %q, %v", payload, err)
		}
	}
	items := []ranking.Item{{ID: "x", Title: string([]byte{0xff})}}
	if _, err := encodeSnapshot(items); !errors.Is(err, errSnapshotInvalid) {
		t.Fatalf("invalid UTF-8 accepted: %v", err)
	}
	items[0].Title = "x"
	items = append(items, items[0])
	if _, err := encodeSnapshot(items); !errors.Is(err, errSnapshotInvalid) {
		t.Fatalf("duplicate IDs accepted: %v", err)
	}
	if _, err := encodeSnapshot(make([]ranking.Item, maxSnapshotItems+1)); !errors.Is(err, errSnapshotSize) {
		t.Fatalf("too many items: %v", err)
	}
	payload := append([]byte("["), bytes.Repeat([]byte("{},"), maxSnapshotItems)...)
	payload = append(payload, []byte("{}]")...)
	if _, err := decodeSnapshot(payload); !errors.Is(err, errSnapshotSize) {
		t.Fatalf("too many decoded items: %v", err)
	}
}
