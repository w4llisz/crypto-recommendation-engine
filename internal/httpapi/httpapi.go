// Package httpapi exposes the recommendation engine over HTTP.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

const strategy = "weighted-v1"

type request struct {
	Interests []string `json:"interests"`
	Limit     *int     `json:"limit"`
}

type response struct {
	Strategy string           `json:"strategy"`
	Items    []ranking.Result `json:"items"`
}

// Recommender is the request-scoped ranking use case.
type Recommender interface {
	Recommend(context.Context, []string, int) ([]ranking.Result, error)
}

func New(engine Recommender) http.Handler {
	return NewWithEvents(engine, nil)
}

// NewWithEvents registers ingestion only when a recorder is supplied.
func NewWithEvents(engine Recommender, recorder EventRecorder) http.Handler {
	mux := http.NewServeMux()
	if recorder != nil {
		mux.HandleFunc("POST /v1/events", ingestEvent(recorder))
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /v1/recommendations", func(w http.ResponseWriter, r *http.Request) {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			fail(w, http.StatusUnsupportedMediaType, "content_type_must_be_application_json")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var req *request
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
		limit := 10
		if req.Limit != nil {
			limit = *req.Limit
		}
		if limit < 1 || limit > 50 {
			fail(w, http.StatusBadRequest, "limit_must_be_between_1_and_50")
			return
		}
		if len(req.Interests) > 20 {
			fail(w, http.StatusBadRequest, "too_many_interests")
			return
		}
		for _, tag := range req.Interests {
			if utf8.RuneCountInString(strings.TrimSpace(tag)) > 64 {
				fail(w, http.StatusBadRequest, "interest_too_long")
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		items, err := engine.Recommend(ctx, req.Interests, limit)
		if err != nil {
			fail(w, http.StatusServiceUnavailable, "recommendations_unavailable")
			return
		}
		writeJSON(w, http.StatusOK, response{Strategy: strategy, Items: items})
	})
	return mux
}

func decodeError(w http.ResponseWriter, err error) {
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		fail(w, http.StatusRequestEntityTooLarge, "request_too_large")
		return
	}
	fail(w, http.StatusBadRequest, "invalid_json")
}

func fail(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
