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

## Completed: M1

- Catalog schema: versioned PostgreSQL migration and disposable-database integration checks added; runtime defaults to the in-memory catalog.
- Demo data: optional, repeatable SQL seed and integration checks added; existing rows are preserved and missing fixture IDs are restored.
- Catalog boundary: request-scoped repository interface, immutable in-memory adapter, service orchestration, context propagation and sanitized HTTP 503 handling added. Ranking behavior is unchanged.
- PostgreSQL reader: implemented a driver-independent `database/sql` catalog adapter with context-aware queries, strict tag decoding, row cleanup and simulated-driver tests. Used by the opt-in PostgreSQL mode and driver-backed repository tests.
- Driver-backed repository checks: pinned lib/pq for opt-in Go integration tests; CI runs the catalog decoder, concurrent event retries, conflict and foreign key rollback assertions against PostgreSQL 16. The runtime uses the same pinned driver.
- Behavior event schema: versioned migration for synthetic impression/click events, global UUID uniqueness, catalog foreign key and receipt timestamp; disposable-database checks for repeatability and first-write-wins inserts added.
- Event writer: driver-independent PostgreSQL repository with READ COMMITTED transaction, atomic insert, separate conflict read and explicit created/duplicate/conflict outcomes. Scripted-driver tests added; driver-backed concurrent PostgreSQL checks and opt-in runtime wiring added.
- Synthetic ingestion API: opt-in POST /v1/events, bounded process-local recorder, explicit HTTP retry/conflict outcomes, request limits and concurrent retry tests. Memory mode remains process-local; PostgreSQL mode uses durable synthetic events and database-wide idempotency.
- Concurrent event SQL checks: three PostgreSQL sessions exercise the first-write-wins transaction protocol under observed lock contention, with identical and conflicting retry assertions and immutable receipt timestamp. CI executes the script; Go driver and HTTP storage integration checks are also included in CI.
- PostgreSQL API mode: explicit storage selection, bounded shared connection pool, fail-closed startup, sanitized errors, catalog foreign key error mapping, and tagged HTTP storage integration checks. The default remains memory; schema migration is manual and the health endpoint is liveness-only.
- Snapshot guard: PostgreSQL reads at most 1,001 rows and rejects snapshots above 1,000 items without returning partial rankings. Boundary and disposable-database recovery tests added; this is not pagination or scalable retrieval.
- Process restart check: launch the built API twice on OS-assigned loopback ports, verify clean SIGTERM shutdown and persisted event retry/conflict semantics across processes, and run the check in the existing PostgreSQL CI job. This does not cover abrupt crashes or database restarts.
- Repository keyset pages: bounded primary-key traversal with parameterized cursors, explicit continuation, shared row decoding and error handling. Simulated-driver tests and an oversized-catalog integration assertion are included; separate page calls do not share a database snapshot, and the recommendation runtime still uses the guarded full snapshot.
- Consistent paged traversal: a deadline-bound, read-only REPEATABLE READ transaction visits bounded pages in one snapshot, with explicit visitor and transaction error handling. Scripted transaction tests and a two-connection PostgreSQL integration check cover the contract. The API continues using the guarded full snapshot.
- Bounded global top-K ranking: shared scoring and tie-breaking, worst-first heap, per-page validation and all-or-error results. Deterministic parity tests cover synthetic catalogs beyond the snapshot guard. Global ID uniqueness is a source contract; the HTTP API is unchanged.
- PostgreSQL HTTP ranking: explicit paged recommendation service, consistent traversal with 100-item pages, existing two-second request deadline, and all-or-error top-K ranking. The standalone List guard remains; memory mode is unchanged. Added a tagged HTTP integration test for parity with full ranking over more than 1,000 synthetic items.
- Graceful shutdown regression: the HTTP pagination integration passed, but the subsequent process restart check failed on SIGTERM. Separate the five-second header timeout from the ten-second shutdown budget, retain forced close on deadline failure, and add a loopback regression test with an incomplete request. Recheck the process restart job before closing M1.
- M1 acceptance: [Go CI run 50040385201](https://github.com/w4llisz/crypto-recommendation-engine/actions/runs/50040385201) for commit 66ab6e6 passed both jobs, including migrations, concurrent idempotency, paged HTTP ranking and process restart. The M1 acceptance criteria are met for the synthetic MVP. Retention, authentication, indexed retrieval, crash recovery and production capacity remain outside this milestone.

## Next task: M2

- Typed recommendation API client: same-origin request, runtime response guards, explicit HTTP/protocol errors, caller-owned cancellation, locked TypeScript compiler and synthetic unit tests. Add a separate frontend verification workflow. No React UI or live API integration is claimed yet.
- Feed request lifecycle: a framework-independent controller publishes typed loading/ready/empty/error states, aborts superseded requests, suppresses late successes and failures by request identity, and supports explicit retry and cleanup. Deterministic deferred-promise tests cover these transitions. No React integration, independent timeout or client cache yet.
- Frontend-to-API contract check: build and launch the real Go API in memory mode on an OS-assigned loopback port; assert the typed client and feed controller agree with its HTTP contract for personalized ranking, cold start, validation errors and recovery. Require bounded startup, HTTP requests and clean SIGTERM exit. Frontend CI runs the check; browser rendering and database integration are separate.
- Feed deadline: default five-second configurable transport budget; timeouts settle as sanitized errors, and cancellation settles superseded or unmounted loads even with a noncooperative transport. Preserve request identity, observe late failures and clear timers/listeners. Mocked-timer regression tests cover deadline, retry, cancellation and cleanup. No server execution guarantee or automatic retry.
- Response byte budget: bound decoded response body buffering to 256 KiB before JSON parsing; reject malformed UTF-8 and oversized bodies, preserve transport errors and cancel unread streams on failure. Add deterministic stream boundary and cleanup tests. This limits the client buffer, not total browser memory or server work.
- Next: add a local React/TypeScript feed with synthetic interest selection, score breakdowns, accessible controls, the existing feed controller and a local development proxy. Verify real API integration and component behavior before closing M2. Do not collect real user behavior or personally identifying data.
