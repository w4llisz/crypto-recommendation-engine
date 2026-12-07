package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/events"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

const validEvent = `{"event_id":"00000000-0000-4000-8000-000000000001","item_id":"btc-basics","event_type":"click"}`

func TestEventAPI(t *testing.T) {
	engine := ranking.NewService(catalog.NewMemory(ranking.DemoCatalog()))
	store, err := events.NewMemory([]string{"btc-basics"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithEvents(engine, store)
	for _, tc := range []struct {
		name, method, media, body string
		status                    int
		response                  string
	}{
		{"unknown field", "POST", "application/json", `{"user_id":"synthetic"}`, 400, `{"error":"invalid_json"}`},
		{"null", "POST", "application/json", `null`, 400, `{"error":"expected_json_object"}`},
		{"empty", "POST", "application/json", `{}`, 400, `{"error":"invalid_event"}`},
		{"invalid type", "POST", "application/json", strings.Replace(validEvent, "click", "purchase", 1), 400, `{"error":"invalid_event"}`},
		{"unknown item", "POST", "application/json", strings.Replace(validEvent, "btc-basics", "unknown", 1), 400, `{"error":"invalid_event"}`},
		{"trailing", "POST", "application/json", validEvent + ` {}`, 400, `{"error":"expected_single_json_object"}`},
		{"oversized", "POST", "application/json", validEvent + strings.Repeat(" ", 4096), 413, `{"error":"request_too_large"}`},
		{"wrong media", "POST", "text/plain", validEvent, 415, `{"error":"content_type_must_be_application_json"}`},
		{"created", "POST", "application/json; charset=utf-8", validEvent, 201, `{"status":"created"}`},
		{"duplicate", "POST", "application/json", validEvent, 200, `{"status":"duplicate"}`},
		{"conflict", "POST", "application/json", strings.Replace(validEvent, "click", "impression", 1), 409, `{"error":"event_id_conflict"}`},
		{"full", "POST", "application/json", strings.Replace(validEvent, "000000000001", "000000000002", 1), 503, `{"error":"events_unavailable"}`},
		{"retry while full", "POST", "application/json", validEvent, 200, `{"status":"duplicate"}`},
		{"wrong method", "GET", "", "", 405, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/v1/events", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || (tc.response != "" && strings.TrimSpace(w.Body.String()) != tc.response) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if tc.response != "" && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing no-store header")
			}
		})
	}
	w := httptest.NewRecorder()
	New(engine).ServeHTTP(w, httptest.NewRequest("POST", "/v1/events", nil))
	if w.Code != 404 {
		t.Fatalf("disabled ingestion status=%d", w.Code)
	}
}

type recorderFunc func(context.Context, events.Event) (events.Outcome, error)

func (f recorderFunc) Record(ctx context.Context, e events.Event) (events.Outcome, error) {
	return f(ctx, e)
}

func TestEventBackendFailure(t *testing.T) {
	for _, backendErr := range []error{errors.New("private backend detail"), nil} {
		h := NewWithEvents(nil, recorderFunc(func(ctx context.Context, e events.Event) (events.Outcome, error) {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 2*time.Second || e.ItemID != "btc-basics" {
				t.Fatal("missing deadline or incorrect event")
			}
			return "unexpected", backendErr
		}))
		r := httptest.NewRequest("POST", "/v1/events", strings.NewReader(validEvent))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusServiceUnavailable || strings.TrimSpace(w.Body.String()) != `{"error":"events_unavailable"}` {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	}
}
