# Engineering roadmap

Each milestone must be demonstrable with automated tests and documented limitations. This is a proposed roadmap, not a claim that future features already exist.

| Milestone | Scope | Acceptance criteria |
|---|---|---|
| M0 — Ranking MVP | Synthetic catalog, ranking, HTTP API | Deterministic ordering, cold start, strict request validation, race tests and local smoke test |
| M1 — Persistence | PostgreSQL catalog and event storage, migrations | Repeatable migrations; integration tests; event idempotency; pagination |
| M2 — Frontend | React + TypeScript personalized content feed | Interest selection, loading/error states, keyboard navigation, typed API client and component tests |
| M3 — Caching and retrieval | Redis cache, candidate retrieval abstraction | Measured hit rate; bounded TTL; timeouts; safe fallback on cache failure |
| M4 — Experiments | Stable experiment assignment and synthetic impression/click events | Reproducible buckets; deduplicated events; CTR denominators documented; offline replay |
| M5 — Reliability | Structured logs, metrics, tracing, load and failure tests | Reproducible benchmark with environment and percentiles; documented error/latency targets; graceful degradation |
| M6 — Delivery | Containers, local Kubernetes, CI/CD; optional AWS/Terraform | Reproducible manifests; readiness probes; secrets excluded; resource limits; teardown instructions |

## Next task: M1

- Catalog schema: versioned PostgreSQL migration and disposable-database integration checks added; runtime still uses the in-memory catalog.
- Demo data: optional, repeatable SQL seed and integration checks added; existing rows are preserved and missing fixture IDs are restored.
- Catalog boundary: request-scoped repository interface, immutable in-memory adapter, service orchestration, context propagation and sanitized HTTP 503 handling added. Ranking behavior is unchanged; no database driver or runtime connection yet.
- PostgreSQL reader: implemented a driver-independent `database/sql` catalog adapter with context-aware queries, strict tag decoding, row cleanup and simulated-driver tests. Not yet wired into the server; live database integration remains unverified.
- Driver-backed repository checks: pinned lib/pq for opt-in Go integration tests; CI runs the catalog decoder, concurrent event retries, conflict and foreign key rollback assertions against PostgreSQL 16. Runtime driver wiring is still pending.
- Behavior event schema: versioned migration for synthetic impression/click events, global UUID uniqueness, catalog foreign key and receipt timestamp; disposable-database checks for repeatability and first-write-wins inserts added.
- Event writer: driver-independent PostgreSQL repository with READ COMMITTED transaction, atomic insert, separate conflict read and explicit created/duplicate/conflict outcomes. Scripted-driver tests added; live concurrent PostgreSQL verification and runtime wiring remain outstanding.
- Synthetic ingestion API: opt-in POST /v1/events, bounded process-local recorder, explicit HTTP retry/conflict outcomes, request limits and concurrent retry tests. No durable writes, real user tracking or multi-instance guarantees yet.
- Concurrent event SQL checks: three PostgreSQL sessions exercise the first-write-wins transaction protocol under observed lock contention, with identical and conflicting retry assertions and immutable receipt timestamp. CI executes the script; Go driver and HTTP integration remain outstanding.
- Next: wire opt-in PostgreSQL API mode with bounded connection configuration, map foreign key errors to the HTTP contract, verify end-to-end requests, and add catalog pagination. Do not store real user behavior or personally identifying data.
