package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

const (
	maxSnapshotBytes = 256 * 1024
	maxSnapshotItems = 1000
)

var (
	errSnapshotSize    = errors.New("snapshot exceeds cache size limit")
	errSnapshotInvalid = errors.New("invalid cache snapshot")
)

// encodeSnapshot serializes a complete catalog, including an empty hit as [].
// Preflight bounds input size before JSON escaping and ranking validation.
func encodeSnapshot(items []ranking.Item) ([]byte, error) {
	if len(items) > maxSnapshotItems {
		return nil, errSnapshotSize
	}
	remaining := maxSnapshotBytes
	charge := func(s string) error {
		// Even empty strings require two quotes in the serialized value.
		if remaining < 2 || len(s) > remaining-2 {
			return errSnapshotSize
		}
		remaining -= len(s) + 2
		if !utf8.ValidString(s) {
			return errSnapshotInvalid
		}
		return nil
	}
	for _, item := range items {
		if err := charge(item.ID); err != nil {
			return nil, err
		}
		if err := charge(item.Title); err != nil {
			return nil, err
		}
		for _, tag := range item.Tags {
			if err := charge(tag); err != nil {
				return nil, err
			}
		}
	}
	if _, err := ranking.New(items); err != nil {
		return nil, errSnapshotInvalid
	}
	if len(items) == 0 {
		return []byte("[]"), nil
	}
	payload, err := json.Marshal(items)
	if err != nil {
		return nil, errSnapshotInvalid
	}
	if len(payload) > maxSnapshotBytes {
		return nil, errSnapshotSize
	}
	return payload, nil
}

// decodeSnapshot limits bytes before JSON decoding and validates the catalog.
// The transport must separately bound bytes read from the cache server.
func decodeSnapshot(payload []byte) ([]ranking.Item, error) {
	if len(payload) > maxSnapshotBytes {
		return nil, errSnapshotSize
	}
	if !utf8.Valid(payload) {
		return nil, errSnapshotInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var items []ranking.Item
	if err := decoder.Decode(&items); err != nil || items == nil {
		return nil, errSnapshotInvalid
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errSnapshotInvalid
	}
	if len(items) > maxSnapshotItems {
		return nil, errSnapshotSize
	}
	if _, err := ranking.New(items); err != nil {
		return nil, errSnapshotInvalid
	}
	return items, nil
}
