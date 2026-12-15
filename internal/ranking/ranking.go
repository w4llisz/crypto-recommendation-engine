// Package ranking implements deterministic, explainable content ranking.
// Scores represent content relevance, not investment returns or advice.
package ranking

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

type Item struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	Popularity float64  `json:"popularity"`
	Freshness  float64  `json:"freshness"`
}

type Breakdown struct {
	Interest   float64 `json:"interest"`
	Popularity float64 `json:"popularity"`
	Freshness  float64 `json:"freshness"`
}

type Result struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Score     float64   `json:"score"`
	Breakdown Breakdown `json:"breakdown"`
}

// Engine owns an immutable copy of its catalog and is safe for concurrent reads.
type Engine struct{ catalog []Item }

func New(items []Item) (*Engine, error) {
	seen := make(map[string]bool, len(items))
	catalog := make([]Item, 0, len(items))
	for _, item := range items {
		if item.ID == "" || seen[item.ID] || strings.TrimSpace(item.Title) == "" {
			return nil, fmt.Errorf("missing or duplicate item identity: %q", item.ID)
		}
		if !validUnit(item.Popularity) || !validUnit(item.Freshness) {
			return nil, fmt.Errorf("item %q: popularity and freshness must be in [0,1]", item.ID)
		}
		seen[item.ID] = true
		item.Tags = normalize(item.Tags)
		catalog = append(catalog, item)
	}
	return &Engine{catalog: catalog}, nil
}

func validUnit(n float64) bool { return !math.IsNaN(n) && n >= 0 && n <= 1 }

func normalize(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

// Recommend scores all catalog items and returns at most limit results.
// With interests: 60% interest overlap, 25% popularity, 15% freshness.
// Cold start: 62.5% popularity, 37.5% freshness (renormalized).
// Scores and components are reported on a 0–100 point scale, rounded to 2 decimals.
func (e *Engine) Recommend(interests []string, limit int) []Result {
	out := make([]Result, 0, len(e.catalog))
	if limit <= 0 {
		return out
	}
	set := interestSet(interests)
	for _, item := range e.catalog {
		out = append(out, scoreItem(item, set))
	}
	sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
	if limit < len(out) {
		out = out[:limit]
	}
	return out
}

func interestSet(interests []string) map[string]bool {
	interests = normalize(interests)
	set := make(map[string]bool, len(interests))
	for _, tag := range interests {
		set[tag] = true
	}
	return set
}

// scoreItem expects normalized, deduplicated item tags.
func scoreItem(item Item, set map[string]bool) Result {
	matches := 0
	for _, tag := range item.Tags {
		if set[tag] {
			matches++
		}
	}
	b := Breakdown{}
	if len(set) == 0 {
		b.Popularity = round(62.5 * item.Popularity)
		b.Freshness = round(37.5 * item.Freshness)
	} else {
		b.Interest = round(60 * float64(matches) / float64(len(set)))
		b.Popularity = round(25 * item.Popularity)
		b.Freshness = round(15 * item.Freshness)
	}
	return Result{ID: item.ID, Title: item.Title, Score: round(b.Interest + b.Popularity + b.Freshness), Breakdown: b}
}

func better(a, b Result) bool {
	if a.Score == b.Score {
		return a.ID < b.ID
	}
	return a.Score > b.Score
}

func round(n float64) float64 { return math.Round(n*100) / 100 }

// DemoCatalog returns fictional relevance inputs for educational crypto content.
func DemoCatalog() []Item {
	return []Item{
		{ID: "btc-basics", Title: "Bitcoin: how transactions work", Tags: []string{"bitcoin", "beginner"}, Popularity: .90, Freshness: .60},
		{ID: "eth-contracts", Title: "Introduction to Ethereum smart contracts", Tags: []string{"ethereum", "development"}, Popularity: .75, Freshness: .85},
		{ID: "sol-consensus", Title: "Understanding Solana consensus", Tags: []string{"solana", "development"}, Popularity: .70, Freshness: .95},
		{ID: "wallet-safety", Title: "Wallet security fundamentals", Tags: []string{"security", "beginner"}, Popularity: .95, Freshness: .80},
	}
}
