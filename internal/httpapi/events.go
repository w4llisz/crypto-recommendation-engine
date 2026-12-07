package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/events"
)

// EventRecorder is the request-scoped synthetic event ingestion use case.
type EventRecorder interface {
	Record(context.Context, events.Event) (events.Outcome, error)
}

type eventRequest struct {
	ID     string `json:"event_id"`
	ItemID string `json:"item_id"`
	Type   string `json:"event_type"`
}

func ingestEvent(recorder EventRecorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			fail(w, http.StatusUnsupportedMediaType, "content_type_must_be_application_json")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var req *eventRequest
		if err := dec.Decode(&req); err != nil {
			decodeError(w, err)
			return
		}
		if req == nil {
			fail(w, http.StatusBadRequest, "expected_json_object")
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			if err == nil {
				fail(w, http.StatusBadRequest, "expected_single_json_object")
			} else {
				decodeError(w, err)
			}
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		outcome, err := recorder.Record(ctx, events.Event{ID: req.ID, ItemID: req.ItemID, Type: req.Type})
		switch {
		case errors.Is(err, events.ErrInvalidEvent):
			fail(w, http.StatusBadRequest, "invalid_event")
		case errors.Is(err, events.ErrConflict):
			fail(w, http.StatusConflict, "event_id_conflict")
		case err != nil:
			fail(w, http.StatusServiceUnavailable, "events_unavailable")
		case outcome == events.Created:
			writeJSON(w, http.StatusCreated, map[string]string{"status": string(outcome)})
		case outcome == events.Duplicate:
			writeJSON(w, http.StatusOK, map[string]string{"status": string(outcome)})
		default:
			fail(w, http.StatusServiceUnavailable, "events_unavailable")
		}
	}
}
