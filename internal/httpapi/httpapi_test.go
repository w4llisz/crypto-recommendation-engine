package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

func TestAPI(t *testing.T) {
	h := New(ranking.NewService(catalog.NewMemory(ranking.DemoCatalog())))
	for _, tc := range []struct {
		name, method, path, contentType, body string
		status                                int
	}{
		{"health", "GET", "/healthz", "", "", 200},
		{"recommend", "POST", "/v1/recommendations", "application/json", `{"interests":["bitcoin"],"limit":1}`, 200},
		{"default", "POST", "/v1/recommendations", "application/json", `{}`, 200},
		{"bad limit", "POST", "/v1/recommendations", "application/json", `{"limit":0}`, 400},
		{"too many tags", "POST", "/v1/recommendations", "application/json", `{"interests":[` + strings.Repeat(`"a",`, 20) + `"a"]}`, 400},
		{"long tag", "POST", "/v1/recommendations", "application/json", `{"interests":["` + strings.Repeat("x", 65) + `"]}`, 400},
		{"unknown field", "POST", "/v1/recommendations", "application/json", `{"oops":1}`, 400},
		{"trailing JSON", "POST", "/v1/recommendations", "application/json", `{} {}`, 400},
		{"null", "POST", "/v1/recommendations", "application/json", `null`, 400},
		{"invalid JSON", "POST", "/v1/recommendations", "application/json", `{`, 400},
		{"oversized", "POST", "/v1/recommendations", "application/json", `{}` + strings.Repeat(" ", 17<<10), 413},
		{"wrong type", "POST", "/v1/recommendations", "text/plain", `{}`, 415},
		{"wrong method", "GET", "/v1/recommendations", "", "", 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status=%d; want=%d; body=%s", w.Code, tc.status, w.Body.String())
			}
			if tc.name == "recommend" {
				var got response
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.Strategy != strategy || len(got.Items) != 1 || got.Items[0].ID != "btc-basics" {
					t.Fatalf("response=%+v", got)
				}
			}
			if tc.name == "default" {
				var got response
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if len(got.Items) != 4 || got.Items[0].ID != "wallet-safety" {
					t.Fatalf("response=%+v", got)
				}
			}
		})
	}
}

type recommenderFunc func(context.Context, []string, int) ([]ranking.Result, error)

func (f recommenderFunc) Recommend(ctx context.Context, interests []string, limit int) ([]ranking.Result, error) {
	return f(ctx, interests, limit)
}

func TestUnavailable(t *testing.T) {
	calls := 0
	h := New(recommenderFunc(func(ctx context.Context, interests []string, limit int) ([]ranking.Result, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 2*time.Second {
			t.Fatal("missing or excessive recommendation deadline")
		}
		return nil, errors.New("sensitive backend detail")
	}))
	r := httptest.NewRequest("POST", "/v1/recommendations", strings.NewReader(`{}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 503 || w.Body.String() != "{\"error\":\"recommendations_unavailable\"}\n" {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 || calls != 1 {
		t.Fatalf("health status=%d recommendation calls=%d", w.Code, calls)
	}
}
