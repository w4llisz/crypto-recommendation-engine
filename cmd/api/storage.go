package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/lib/pq"
	"github.com/w4llisz/crypto-recommendation-engine/internal/catalog"
	"github.com/w4llisz/crypto-recommendation-engine/internal/events"
	"github.com/w4llisz/crypto-recommendation-engine/internal/httpapi"
	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// Bump the version when the synthetic demo fixture or snapshot schema changes.
const demoCacheKey = "catalog:v1:demo"

// newHandler owns the selected storage lifetime. PostgreSQL is explicit opt-in;
// a failed database startup must never silently fall back to memory.
func newHandler(ctx context.Context, mode, dsn, redisAddr string, ingest bool) (http.Handler, func(), error) {
	switch mode {
	case "", "memory":
		handler, _, err := newMemoryHandler(redisAddr, ingest)
		if err != nil {
			return nil, nil, err
		}
		return handler, func() {}, nil
	case "postgres":
		if redisAddr != "" {
			return nil, nil, errors.New("REDIS_ADDR is supported only in memory mode")
		}
		return postgresHandler(ctx, dsn, ingest)
	default:
		return nil, nil, errors.New("STORAGE_MODE must be memory or postgres")
	}
}

// newMemoryHandler returns the optional cache alongside the composed handler
// so internal diagnostics can inspect the same instance that serves requests.
func newMemoryHandler(redisAddr string, ingest bool) (http.Handler, *catalog.CachedCatalog, error) {
	items := ranking.DemoCatalog()
	var reader ranking.Catalog = catalog.NewMemory(items)
	var cached *catalog.CachedCatalog
	if redisAddr != "" {
		cache, err := catalog.NewRedisSnapshotCache(redisAddr)
		if err != nil {
			return nil, nil, err
		}
		cached, err = catalog.NewCachedCatalog(reader, cache, demoCacheKey, 30*time.Second, 250*time.Millisecond, 1000)
		if err != nil {
			return nil, nil, err
		}
		reader = cached
	}
	var recorder httpapi.EventRecorder
	if ingest {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		store, err := events.NewMemory(ids, 10000)
		if err != nil {
			return nil, nil, err
		}
		recorder = store
	}
	return httpapi.NewWithEvents(ranking.NewService(reader), recorder), cached, nil
}

func postgresHandler(ctx context.Context, dsn string, ingest bool) (http.Handler, func(), error) {
	if dsn == "" {
		return nil, nil, errors.New("DATABASE_URL is required for PostgreSQL storage")
	}
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, nil, errors.New("invalid PostgreSQL connection configuration")
	}
	db := sql.OpenDB(connector)
	cleanup := func() { _ = db.Close() }
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		cleanup()
		// Driver errors can include connection details. Do not log them.
		return nil, nil, errors.New("PostgreSQL startup connection check failed")
	}
	reader, err := catalog.NewPostgres(db)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	var recorder httpapi.EventRecorder
	if ingest {
		writer, err := events.NewPostgres(db)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		recorder = postgresEventRecorder{writer}
	}
	return httpapi.NewWithEvents(ranking.NewPagedService(reader, catalog.MaxPageSize), recorder), cleanup, nil
}

// Translate only the known catalog foreign key violation to a client error.
// Other database failures remain sanitized 503 responses at the HTTP boundary.
type postgresEventRecorder struct{ writer *events.Postgres }

func (r postgresEventRecorder) Record(ctx context.Context, event events.Event) (events.Outcome, error) {
	outcome, err := r.writer.Record(ctx, event)
	var pgErr *pq.Error
	if errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.Constraint == "behavior_events_item_id_fkey" && pgErr.Table == "behavior_events" && pgErr.Schema == "public" {
		return "", events.ErrInvalidEvent
	}
	return outcome, err
}
