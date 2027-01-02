# Crypto Recommendation Engine

An explainable content recommendation service for a fictional digital-asset learning platform. The project explores candidate retrieval, ranking, and online experimentation, with an emphasis on reliability and operability.

**Status:** early MVP. No exchange integration, live trading, price prediction, user accounts, or investment advice. The catalog and its popularity/freshness values are synthetic. This is an independent project, not affiliated with any exchange.

## Quick start

Requires Go 1.23 or newer (use a currently supported Go release for deployment). The API uses a pinned PostgreSQL driver; the default in-memory mode does not require a database.

```sh
go run ./cmd/api
```

The server binds to `127.0.0.1:8080` by default. Set `HTTP_ADDR` to override it. For isolated local tests, `HTTP_ADDR=127.0.0.1:0` lets the OS select a free port; the startup log reports the actual bound address. Do not expose the prototype to the internet: authentication and rate limiting are not implemented.

```sh
curl http://127.0.0.1:8080/healthz
curl -s http://127.0.0.1:8080/v1/recommendations \
  -H 'Content-Type: application/json' \
  -d '{"interests":["bitcoin"],"limit":2}'
```

Example first result (synthetic data):

```json
{
  "id": "btc-basics",
  "title": "Bitcoin: how transactions work",
  "score": 91.5,
  "breakdown": {"interest": 60, "popularity": 22.5, "freshness": 9}
}
```

## API contract

- `GET /healthz`: liveness check.
- `POST /v1/recommendations`: JSON object with optional `interests` (up to 20 tags, each at most 64 characters after trimming) and `limit` (1–50, default 10). The response includes `strategy` and `items`. Empty interests invoke cold-start ranking. The built-in demo catalog contains four items; PostgreSQL mode ranks the full catalog using bounded pages within the request deadline.
- Scores are relevance points between 0 and 100, not confidence probabilities. Equal scores are ordered by item ID.
- Invalid JSON and input constraints return 400; request bodies exceeding 16 KiB return 413; unsupported media types return 415. Go's HTTP router handles other paths and methods.
- A catalog load, validation, or recommendation failure returns HTTP 503 with `{"error":"recommendations_unavailable"}` rather than exposing internal errors or silently returning an empty successful response. The recommendation context has a two-second deadline and inherits client cancellation. The deadline is cooperative, not a guarantee of preemption. `/healthz` remains a liveness check, independent of catalog availability.

### Optional synthetic event ingestion

The default server does not register the event endpoint. To exercise the ingestion contract locally, start the server with:

```sh
SYNTHETIC_EVENTS=1 go run ./cmd/api
```

Then send a fictional impression or click (generate a fresh UUID for each distinct synthetic event):

```sh
curl -i http://127.0.0.1:8080/v1/events -H 'Content-Type: application/json' -d '{"event_id":"00000000-0000-4000-8000-000000000001","item_id":"btc-basics","event_type":"click"}'
```

- `POST /v1/events` accepts a single JSON object with only `event_id` (canonical lowercase UUID), `item_id` (a demo catalog ID) and `event_type` (`impression` or `click`).
- First acceptance returns 201 with `{"status":"created"}`; an identical retry returns 200 with `{"status":"duplicate"}`; a reused ID with different valid payload returns 409 with `{"error":"event_id_conflict"}`. Never generate a new ID when retrying the same event.
- Invalid events or JSON return 400, bodies over 4 KiB return 413, unsupported media types return 415, and storage failures return sanitized 503 errors. The recorder receives a cooperative two-second context deadline and client cancellation.
- In the default storage mode, the opt-in adapter is in memory only, limited to 10,000 distinct event IDs per process. It never evicts existing IDs to make room; when full it rejects new events with 503 while still recognizing retries. Restarting the process loses all events and idempotency history. Multiple server instances do not share state. No timestamps or real user data are collected.
- The HTTP layer uses the `EventRecorder` interface for both storage modes. PostgreSQL mode persists events and shares idempotency across processes using the same database; retention and rate limiting are future work. The endpoint does not affect recommendation scores. Do not expose this unauthenticated demo or send real behavior.

## Ranking design

```text
Request -> validation -> recommendation service -> catalog repository
        -> memory: validate snapshot -> score -> sort -> top N -> JSON
        -> postgres: consistent pages -> score -> bounded top K -> JSON
```

For normalized, deduplicated interest tags:

```text
interest = matching distinct tags / distinct requested tags
score = 60 * interest + 25 * popularity + 15 * freshness
```

For cold start, score = 62.5 * popularity + 37.5 * freshness. Popularity and freshness are bounded inputs in [0, 1], not market data. Components are rounded to two decimals before summation. The memory adapter copies its inputs and returns independent snapshots (including nested tags). The memory recommendation service loads and validates a snapshot per request, then uses the immutable ranker. The consumer-owned `ranking.Catalog` and `ranking.PagedCatalog` interfaces accept a context without coupling HTTP or scoring logic to a driver. PostgreSQL mode explicitly selects the paged recommendation service.

The memory implementation copies and validates all candidates, scans them and sorts them: O(N * T + N log N), where T is the average candidate tag count, plus request interest normalization. This is suitable for a small catalog, not a claim of production-scale throughput. PostgreSQL mode uses the bounded top-K path below. Future work will consider indexed retrieval after measurement.

### Bounded global top-K ranking

The pure ranking package now exposes `RankPages(ctx, interests, limit, source)` for a consistent, synchronously visited page source. Limits are 1–50. It shares scoring, rounding and tie-breaking with the full-sort engine. A worst-first heap retains at most K results; a better candidate replaces the root. Final results are sorted by descending score, then ascending ID. All pages must succeed before results are returned, and cancellation or a source/validation error returns no partial ranking.

The source must guarantee globally unique candidate IDs (for example, a PostgreSQL primary key in one consistent traversal) and propagate visitor errors. The ranker detects duplicates within a page, but deliberately does not retain an unbounded cross-page ID set. The heap uses O(K) retained results and O(N log(K+1) + K log(K+1)) comparison work, plus scoring, per-page validation/copying and retrieval. Page memory and interest normalization are additional costs; row count is not a byte limit. Every candidate still needs to be read. These are algorithmic bounds, not measured performance.

The deterministic unit tests compare complete results, including breakdowns, with full sorting over synthetic catalogs of up to 1,204 items, varied page sizes, limits, interests and tie boundaries. PostgreSQL HTTP recommendations now use `PagedService` with `VisitPages` and `RankPages`, a page size of 100 and the existing two-second request deadline. The guarded `List` method remains available for small snapshots but no longer limits the HTTP path. A tagged HTTP integration test inserts 1,002 synthetic candidates, including a winner beyond the first page, and compares complete top-50 results with full sorting for cold-start and personalized requests. It removes the inserted fixtures on completion.

## PostgreSQL schema (M1, complete)

The first versioned migration defines the catalog schema. The API defaults to the in-memory demo catalog; PostgreSQL mode is opt-in. PostgreSQL 16 is used in CI.

Apply the migration to a dedicated development database using `psql` (configure `DATABASE_URL` locally; never commit credentials):

```sh
psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f migrations/0001_catalog.sql
```

The migration records its version in `public.recommendation_schema_migrations` and holds a transaction-scoped advisory lock. Reapplying it is a no-op after the first successful commit. Versioned migrations are forward-only: never edit a migration that has already been applied. Future migrations must use the same lock key and their own version. The ledger is not a schema drift detector.

To run the migration integration checks, use a **fresh disposable database** (the test commits a synthetic sentinel row):

```sh
bash tests/postgres/catalog_migration_test.sh psql "$DATABASE_URL"
```

The checks cover repeated application, data preservation, uniqueness, score bounds and non-null tags. CI uses a disposable PostgreSQL service container.

### Optional demo catalog

After applying the migration, seed the four synthetic catalog items used by the in-memory Go demo:

```sh
psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f fixtures/catalog_demo.sql
```

Run this only in development or test databases. The seed is separate from the versioned schema migrations and never runs automatically. It inserts missing IDs in one transaction, skips conflicts on the primary key, and does not reset edited rows or delete unrelated data. Reapplying it restores missing demo IDs; use a new disposable database for a pristine fixture set. Keep the SQL values aligned with `ranking.DemoCatalog` when editing fixtures.

The seed integration checks require a **disposable database with unused fixture IDs** because they insert, update and delete synthetic test rows:

```sh
bash tests/postgres/catalog_seed_test.sh psql "$DATABASE_URL"
```

Do not run the seed test after manually seeding that same database. CI runs it after the migration checks, using the same disposable service. It verifies fixture values, repeatability, preservation of edited and unrelated rows, and restoration of missing fixtures. The API now reads through the catalog repository interface with an in-memory adapter. A read-only PostgreSQL catalog adapter is available in `internal/catalog/postgres.go` and implements `ranking.Catalog` using a caller-owned `*sql.DB`. It issues one context-aware query against `public.catalog_items`, converts the PostgreSQL tag array to JSON text, rejects null elements and nested arrays, and returns no partial snapshot on query, scan or iteration failure. The ranker still validates item identities and score bounds. An empty catalog returns an empty snapshot. The adapter neither opens nor closes the database pool.

The adapter has standard-library `database/sql` connector tests covering row decoding, cancellation and error handling. These are simulated driver tests, not PostgreSQL integration tests. The pinned PostgreSQL driver is used by the runtime and opt-in repository integration tests. The default API still uses the in-memory catalog. The standalone PostgreSQL `List` method reads at most 1,001 rows in one ordered query and rejects snapshots above 1,000 items. This guard avoids silently returning an arbitrary prefix and remains in place for callers of `List`. The HTTP recommendation path instead uses consistent paged traversal, with sanitized HTTP 503 on traversal or ranking failure. Neither approach bounds bytes or total database execution cost.

### Repository keyset pagination

The PostgreSQL adapter exposes `Page(ctx, afterID, limit)` for bounded catalog reads in database primary-key order. Use an empty cursor for the first page, then the returned last item ID for the next page. The page size is 1–100; the query reads at most one additional row to detect continuation. An empty next ID indicates that no additional row was observed. The cursor is a parameterized SQL value, not an offset or a SQL fragment. Errors and cancellation return no partial page or continuation.

Each call uses its own database statement snapshot. An unchanged catalog can be traversed without skips or duplicates, but inserts, deletes or edits between pages can change what is observed. The endpoint uses `VisitPages`, not independent calls to `Page`. A single page must never be ranked as though it were the entire catalog. Page size bounds returned rows, not bytes or database work.

The existing tagged catalog-limit integration check also traverses the oversized synthetic catalog in pages and compares all IDs with a single ordered reference query. No new migration or dependency is required.

### Consistent paged traversal

For a complete traversal, `VisitPages(ctx, limit, visit)` reads all pages in one read-only PostgreSQL REPEATABLE READ transaction. The caller must supply a context deadline. Each nonempty page (at most 100 items) is delivered synchronously after its rows are closed; concurrent committed writes after the first query do not change that transaction's snapshot. Errors from queries, the visitor, cancellation or commit abort the operation. The visitor must keep work bounded and provisional until traversal succeeds; callbacks are not rolled back and must not publish partial results. A deadline is cooperative and cannot interrupt a blocked callback. The repository pins one connection for the traversal, so long snapshots can consume pool capacity and delay vacuum cleanup. The PostgreSQL HTTP path uses this primitive for exact ranking, not scalable candidate recall. A large or slow catalog can exhaust the request deadline; no partial result or memory fallback is returned.

The existing tagged PostgreSQL integration suite includes a two-connection check: after the first page is read, another transaction updates a later synthetic item and inserts a new one. The traversal must match the original full snapshot, and a subsequent read must observe the committed changes. Run only against a migrated disposable database with unused `go-catalog-snapshot-test-*` IDs. The existing `go test -mod=readonly -race -tags=postgres_integration -count=1 -timeout=60s ./tests/postgres` command runs the check.

### Synthetic behavior event schema

After applying `0001_catalog.sql`, apply the second forward-only migration:

```sh
psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f migrations/0002_events.sql
```

`public.behavior_events` stores only synthetic impression and click events: a client-generated UUID per event (the global idempotency key), an existing catalog item ID, an allowed event type and a database receipt timestamp. No user identifiers, IP addresses, free-form payloads or trading data are stored. The foreign key prevents deleting referenced catalog items; future retention or catalog retirement policies must handle those references explicitly.

The primary key prevents duplicate IDs under concurrent inserts. The driver-independent writer in `internal/events/postgres.go` uses a caller-owned `*sql.DB`, a READ COMMITTED transaction and `INSERT ... ON CONFLICT (event_id) DO NOTHING`. It returns `Created` for the first committed write, `Duplicate` for an identical retry and `ErrConflict` for a reused ID with a different item or event type. A separate SELECT after a conflicting insert uses a fresh READ COMMITTED snapshot; `FOR SHARE` protects the existing row while comparing it. No event or receipt timestamp is overwritten. The writer accepts canonical lowercase UUID text, nonempty trimmed UTF-8 item IDs without NUL, and the two allowed event types. Database errors, including foreign key violations and uncertain commit outcomes, are returned to the caller; after an ambiguous commit, retry with the same event ID and payload. This design assumes events are not concurrently retired by a separate maintenance process; a missing conflicting row is treated as an error, not a successful duplicate. The scripted database/sql driver tests check SQL parameters, transaction lifecycle, validation and retry/conflict outcomes, but do not prove PostgreSQL concurrency behavior. The PostgreSQL adapter is wired into the opt-in database mode; the repository integration tests exercise concurrent PostgreSQL retries.

Run the repeatability and constraint checks only against a disposable database with unused event-test IDs; the script commits synthetic rows:

```sh
bash tests/postgres/events_migration_test.sh psql "$DATABASE_URL"
```

The test applies both migrations in order, reruns the event migration, checks preservation of the original event and timestamp, exercises first-write-wins inserts and verifies uniqueness, event type and foreign key constraints. CI runs these checks after the catalog migration and seed checks. No production database is required.

### Concurrent event SQL checks

Run against a disposable PostgreSQL 16 database with unused concurrency-test IDs (the script commits a synthetic item and event):

```sh
bash tests/postgres/events_concurrency_test.sh psql "$DATABASE_URL"
```

Three independent sessions exercise the SQL transaction pattern under actual lock contention. The first transaction holds an uncommitted event; two other sessions attempt an identical retry and a conflicting payload. The first transaction waits until both inserts are observed waiting on locks, then commits. The test checks the duplicate and conflict outcomes, exactly one stored event, and preservation of the original receipt timestamp. The sessions must use the same database role and have normal access to their own activity in `pg_stat_activity` (activity tracking must be enabled). Bounded waits fail the check rather than silently skipping contention.

This is a database-level integration check of the SQL protocol, not a test of the Go driver, connection pool, or HTTP adapter. It runs in the existing disposable PostgreSQL CI job alongside the Go repository and HTTP storage integration checks.

### Go repository integration checks

The `postgres_integration` build tag enables a driver-backed test of both Go repositories using `github.com/lib/pq` v1.12.3. Run only against an already migrated, disposable PostgreSQL 16 database with unused `go-repository-test-*` IDs (the test commits synthetic rows). Set `POSTGRES_TEST_DATABASE_URL` locally; never commit connection credentials. Missing configuration fails the tagged test rather than silently skipping it.

```sh
go test -mod=readonly -race -tags=postgres_integration -count=1 -timeout=60s ./tests/postgres
```

The test uses a four-connection pool, checks catalog decoding, submits 12 identical concurrent events, asserts exactly one creation and 11 duplicates, checks a retry through a new repository instance, rejects a conflicting payload, verifies the stored timestamp is unchanged, and checks foreign key failure and rollback using SQLSTATE 23503. These are correctness assertions, not a throughput benchmark or proof of observed lock contention (the separate SQL protocol test checks that). CI runs the tagged tests after the SQL migration and concurrency checks against its disposable service. A separate catalog-limit test inserts 1,001 synthetic rows with unused `go-catalog-limit-test-*` IDs, verifies oversized snapshots fail without partial results, removes those rows, and checks the repository can read again. The default server remains in memory; the opt-in PostgreSQL mode uses the same repositories.

### Opt-in PostgreSQL API storage

Use a dedicated local development database containing only synthetic data. Apply both migrations and the optional demo seed first. Set `DATABASE_URL` in your local environment (use a bounded driver `connect_timeout=5` and the appropriate TLS configuration; disable TLS only for isolated local tests). Never commit credentials.

```sh
STORAGE_MODE=postgres SYNTHETIC_EVENTS=1 go run ./cmd/api
```

- `STORAGE_MODE` accepts `memory` (the default, including when unset) or `postgres`. Only the latter uses `DATABASE_URL`. An invalid mode, missing or invalid database configuration, or failed startup ping stops startup; there is no silent memory fallback.
- A single caller-owned pool serves both repositories, with eight maximum open connections, four idle connections, five minutes maximum idle time, and a 30-minute connection lifetime. These are conservative demo defaults, not measured production tuning. A five-second startup ping context and the existing two-second request contexts are cooperative deadlines. The pool closes after HTTP shutdown.
- Migrations and seed data are not applied automatically. The startup ping checks connectivity, not schema readiness; `/healthz` remains a liveness check. A missing schema or database outage returns sanitized HTTP 503 responses from the affected endpoint.
- Event ingestion still requires `SYNTHETIC_EVENTS=1`. A missing catalog item returns HTTP 400; a reused ID with a different payload returns 409. Retry the same event ID after uncertain outcomes. Other database errors remain sanitized 503 responses. There is no database event retention or capacity limit yet; use only a disposable database and synthetic events.

The HTTP integration test constructs the same runtime handlers against a migrated disposable PostgreSQL database. It checks database-only recommendations, event persistence across independent pool lifetimes, duplicate and conflict responses, unknown-item error mapping and storage-unavailable responses after pool closure. It does not test the actual listening socket or process signals. Run it with unused `go-http-storage-test-*` IDs and event UUIDs ending in 0301 and 0302, using the same test database configuration as the repository checks. The paged ranking test also requires unused `zz-paged-http-test-*` fixture IDs.

```sh
go test -mod=readonly -race -tags=postgres_integration -count=1 -timeout=60s ./cmd/api
```

### PostgreSQL process restart check

On Unix, a separate integration check launches the compiled API twice over real loopback HTTP sockets, sends SIGTERM to each process and requires a clean exit. It checks that the first synthetic event is created, an identical retry after restart is a duplicate, a conflicting payload is rejected, and exactly one unchanged event remains in PostgreSQL. The OS allocates each listening port; startup and shutdown waits are bounded. This verifies an orderly restart, not a database crash or forced process termination. The HTTP server allows five seconds for request headers and ten seconds for graceful shutdown, leaving time for newly accepted connections to expire and for the server to observe quiescence. The process test allows up to 15 seconds for each exit (including race-detector overhead). A loopback regression test in the ordinary Go suite leaves a newly accepted connection open without sending headers and requires graceful shutdown to succeed. If the shutdown deadline is exceeded, the server still closes remaining connections and reports failure.

Run only against a migrated disposable database with unused catalog ID `go-process-test-item` and event UUID `00000000-0000-4000-8000-000000000401`; the check commits synthetic rows. Set `POSTGRES_TEST_DATABASE_URL` in the local environment and use the same Go toolchain to build and test:

```sh
tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT
go build -mod=readonly -race -o "$tmpdir/api" ./cmd/api
POSTGRES_TEST_API_BINARY="$tmpdir/api" go test -mod=readonly -race \
  -tags=postgres_process_integration -count=1 -timeout=60s ./cmd/api
```

CI runs this check in the existing PostgreSQL service job after the handler integration tests.

## Frontend API client (M2, in progress)

The first frontend slice is a framework-independent TypeScript client in `frontend/src/recommendations.ts`. It uses the existing same-origin `POST /v1/recommendations` contract and exposes the strategy, ranked items and score breakdown. The response is treated as untrusted JSON and checked at runtime (including score bounds, a maximum of 50 items and unique IDs); invalid responses fail explicitly rather than being rendered. Empty feeds are valid. HTTP failures preserve only the status, and network failures and caller-owned cancellation propagate. No cookies, redirects, implicit retries, or real user data are needed. The Go API remains the authority for request validation.

Before JSON parsing, the client reads at most 256 KiB (262,144 bytes) of decoded response body into a bounded buffer. It counts stream bytes rather than trusting Content-Length, accepts the exact limit, rejects oversized or invalid UTF-8 bodies as protocol errors, and cancels unread bodies on early failure. Network and cancellation errors still propagate. The fixed budget is a defensive MVP policy, not a benchmark or a hard process memory limit: transport buffers, individual chunks, decoded text and parsed objects require additional memory. A larger legitimate catalog response may need a revised contract or budget. The stream tests cover exact and exceeded limits, multibyte text, misleading headers, invalid encoding and cleanup.

Use Node.js 22 and the locked TypeScript toolchain:

```sh
cd frontend
npm ci --ignore-scripts
npm run typecheck
npm test
```

The test command compiles the client and feed controller and uses Node's built-in test runner with injected fetch implementations, deferred promises and synthetic responses. Frontend CI is separate from Go CI. These unit tests do not exercise a live API or browser. The separate loopback contract check below exercises the compiled Go API. The React feed and loopback development proxy are described below. The render tests exercise static markup; the browser smoke check below exercises real keyboard interactions. Synthetic event submission remains future work.

### Feed request lifecycle

`frontend/src/feed.ts` exposes a framework-independent `FeedController`. Each load publishes a discriminated `FeedState`: `loading`, `ready`, `empty`, or `error`. Successful states carry the validated API response; errors expose no raw diagnostic. Each new load aborts the previous request and uses controller identity to reject stale success or failure callbacks, including when a transport ignores cancellation. Explicit retry is another load; there are no automatic retries or caching.

The React feed owns one stable controller per component, calls `load(request, setState)` when its request changes, and calls `cancel()` during effect cleanup. Cancellation invalidates the current request without publishing a new state; the caller owns presentation after cleanup. Each feed load has a five-second transport deadline by default, configurable as the second `FeedController` constructor argument (positive integer milliseconds up to 2,147,483,647). A deadline aborts the transport signal with `TimeoutError` and settles the active load as a sanitized `error`, even if an injected transport ignores cancellation. Manual cancellation or supersession also settles the old load without publishing an error. Timers and abort listeners are cleared on settlement, late transport failures are observed, and retries remain explicit. This is a UI waiting budget, not a server execution limit or a hard wall-clock guarantee when the JavaScript event loop is suspended. Direct calls to `fetchRecommendations` still require caller-owned cancellation. Deterministic tests use deferred promises and mocked timers to cover deadlines, late responses, cleanup and retry without waiting for real time or a live server.

### Frontend-to-API contract check

On Unix with Node.js 22 and the Go toolchain, run from the repository root after installing the locked frontend dependencies:

```sh
tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT
go build -mod=readonly -o "$tmpdir/api" ./cmd/api
(cd frontend && RECOMMENDATION_API_BINARY="$tmpdir/api" npm run test:integration)
```

The test launches the compiled API in memory mode on an OS-assigned loopback port with synthetic event ingestion disabled and a minimal child environment. It checks liveness, personalized ranking and score explanation, cold start, limit validation and feed-controller error recovery over real HTTP. Node adapts the known relative API path to the local origin. Bounded startup, requests and process cleanup fail the test on timeout; SIGTERM must result in a clean exit, with SIGKILL as a last-resort cleanup only. Frontend CI builds the Go API and runs the check separately from the mocked unit tests. This checks the synthetic HTTP contract, not browser CORS, React rendering, PostgreSQL behavior or production latency.

### Local React feed

Start the default in-memory API in one terminal with `go run ./cmd/api`. In another terminal:

```sh
cd frontend
npm ci --ignore-scripts
npm run dev
```

Open the loopback address printed by Vite (normally http://127.0.0.1:5173). The development proxy forwards only the recommendation endpoint to the default loopback API. The native checkboxes select fictional interest tags; no selection uses cold-start ranking. The feed reuses the typed API client and controller, cancels previous loads on interest changes or cleanup, and shows loading, empty, error/retry and ordered score explanations. No identity, analytics, events or investment recommendations are collected. Do not expose the development server publicly.

`npm run build:ui` builds browser assets into `frontend/dist-ui/` without deploying them. The static React render tests check initial controls, status/error markup, ranked order, score breakdown and escaping of untrusted text. They do not exercise browser events, focus, effect cleanup or proxy behavior in a browser. The separate real HTTP contract test covers the client/API boundary.

### Browser smoke check

On a local Unix machine with Python 3.13, Node.js 22, Go and Chrome installed, run from the repository root:

```sh
tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT
go build -mod=readonly -o "$tmpdir/api" ./cmd/api
python3 -m venv "$tmpdir/venv"
"$tmpdir/venv/bin/python" -m pip install -r frontend/test/browser/requirements.txt
(cd frontend && npm ci --ignore-scripts)
RECOMMENDATION_API_BINARY="$tmpdir/api" "$tmpdir/venv/bin/python" frontend/test/browser/smoke.py
```

The test requires free loopback ports 8080 and 5173 and starts the real in-memory API (events disabled) and Vite development server. Playwright drives headless Chrome; set `BROWSER_EXECUTABLE` to use an installed Chromium-compatible browser instead. It asserts initial cold-start ordering, native Tab/Space selection and focus, personalized score display, deselection, a superseded personalized response and a newer cold-start response, a single injected HTTP 503 with sanitized UI, and retry against the real API. The supersession check deliberately ignores the older fetch's transport abort and holds its real response until the newer request renders; it verifies the older signal is aborted and the released response does not replace the current feed or surface an error. This is a browser-boundary fault injection, not a claim that server work was canceled. Startup, browser assertions and process cleanup are bounded. Browser dependencies are isolated and version-pinned separately from the application. Frontend CI runs the smoke check using its installed Chrome. This is one browser and a synthetic fixture, not cross-browser coverage, a full accessibility audit or PostgreSQL integration.

## Candidate snapshot cache contract (M3)

`catalog.CachedCatalog` is an opt-in cache-aside decorator for the existing `ranking.Catalog` snapshot interface. It caches complete synthetic candidates, not ranked results or request interests. Use a versioned, source-specific key such as `catalog:v1:demo`; never include user identifiers. A valid empty hit is distinct from a miss. Hits are checked for item count and ranking validity; misses, invalid entries, and cache errors fall back to the authoritative source. A source error is not masked. A failed cache fill does not discard a successful source read.

The constructor requires positive limits: TTL up to five minutes, per-operation timeout up to one second, and at most 1,000 cached items. These are defensive MVP ceilings, not measured targets. An oversized source result is returned intact without caching. Cache data is copied at the boundary, and the caller's cancellation takes precedence over fallback. Cache adapters must enforce TTL, concurrency safety, and cooperative cancellation; the decorator cannot preempt a blocking adapter. Item count is not a serialized byte budget.

This decorator has deterministic stub-backed tests and is used only when the optional local memory-mode cache is enabled. Eviction policy, cache stampede protection, and indexed candidate retrieval are not implemented. The decorator exposes process-local cumulative counters through its concurrency-safe `Stats()` method: valid hits (including empty hits), misses, invalid hits, read errors, parent-canceled reads, successful writes, write errors and skipped writes. A completed read is counted in exactly one category; a request canceled before reading is excluded. The usable hit rate is hits divided by hits + misses + invalid hits + read errors, excluding parent-canceled reads (undefined when the denominator is zero). A read error includes a cache-operation deadline; an invalid hit is a returned snapshot rejected by the decorator. A codec rejection returned as an adapter error is a read error. A write deadline counts as an error even if the adapter reports success. Skipped writes are successful source loads rejected by the decorator's cacheability check; source failures and parent cancellation before filling do not count as writes. Counters reset on restart, contain no labels or request data, and are not exported through HTTP yet. In-flight requests may have read outcomes without write outcomes. Runtime hit rate is measured only in the controlled handler integration workload described below; there is no production traffic measurement. The default memory and PostgreSQL runtime paths are unchanged when no Redis address is supplied; PostgreSQL's bounded paged traversal is never replaced by this full-snapshot adapter.


The internal snapshot codec now bounds JSON payloads to 256 KiB and 1,000 items. It preflights string bytes and empty-string overhead before encoding, checks the actual escaped payload length, and validates decoded catalog data. Empty snapshots are encoded as `[]`; malformed JSON, invalid UTF-8, unknown fields, trailing JSON and invalid ranking inputs are rejected. These are defensive limits, not performance measurements or a complete integrity check. The codec does not bound bytes already buffered by the network client: the Redis transport must implement bounded reads and TTL separately. The codec is used by the optional Redis adapter.

The development-only `catalog.RedisSnapshotCache` implements `SnapshotCache` over RESP2 using literal loopback addresses only. It supports GET and atomic SET with PX expiration (1 ms to 5 minutes, rounded down to whole milliseconds), rejects oversized bulk replies before allocating the payload, limits reply headers to a 4 KiB reader, and closes each connection after one operation. Each network operation has a one-second ceiling and inherits caller cancellation. This intentionally narrow transport has no pooling, authentication, TLS, cluster support or automatic retries; it is not a production Redis client. It does not limit kernel socket buffers or Redis server work. Default runtime storage is unchanged.

### Optional local Redis runtime

With a trusted, disposable Redis service on loopback, start `REDIS_ADDR=127.0.0.1:6379 go run ./cmd/api`. An unset or empty `REDIS_ADDR` disables caching; nonempty values require a literal loopback endpoint and memory storage (including the default mode). PostgreSQL plus Redis is rejected at startup rather than silently changing the paged ranking path. There is no startup Redis ping: a syntactically valid but unavailable cache falls back to the demo catalog on each request. The versioned key `catalog:v1:demo` caches candidates, not interests, event data or ranked results. Bump its version when the demo fixture or snapshot schema changes. TTL is 30 seconds and each cache operation has a 250 ms budget within the existing two-second recommendation deadline. These defaults are defensive, not benchmark results. The cache is trusted local development infrastructure; other writers can change valid cached results, so never share it with untrusted workloads. No public metrics or production cache configuration is provided.

With a disposable local Redis instance listening on loopback, run `REDIS_TEST_ADDR=127.0.0.1:6379 go test -race -count=1 -run '^TestRedisIntegration$' ./internal/catalog`. The integration test uses unique expiring synthetic keys and checks miss, hit, empty hit, expiration and an oversized reply. Go CI runs it with a dedicated Redis service container. No external cache or deployment is required. To exercise the actual HTTP handler composition, run `REDIS_TEST_ADDR=127.0.0.1:6379 go test -race -count=1 -run '^TestRedisRuntimeIntegration$' ./cmd/api` against a disposable instance only: this test writes the fixed demo key, proves a valid empty hit is served, waits for expiry, and checks a miss fills Redis with the same ranking as uncached mode. A separate loopback failure test checks that cache transport errors leave the HTTP response unchanged. These tests exercise the handler in process, not a separately launched Redis-enabled API binary. The Redis handler test also checks the actual decorator counters for the seeded empty hit, then measures one cold request followed by three identical warm requests after expiry. The expected usable hit rate for that four-request synthetic workload is 3/4 (75%), with one successful fill and no read errors; the seeded empty-hit probe is excluded from that denominator. The transport failure test asserts one read error and one write error. Run the Redis handler command above with `-v` to see the measured counters in the test log. This is a reproducible correctness check, not a load test, a latency benchmark or a representative production hit rate. No HTTP metrics endpoint is introduced.

Overlapping cache misses or read failures now share one in-flight source load and cache fill per decorator instance. Each waiter can cancel independently; if the leader is canceled, surviving waiters can elect a new leader using their own context. Source errors are shared only within the active flight, and returned snapshots are copied for each waiter. The `Coalesced` counter records joins (including retries), not cache hits. Reads that arrive after a flight completes may still trigger a new fill. This is process-local coalescing, not a distributed lock or a concurrency limit; source cancellation remains cooperative. Run `go test -race -count=20 -run TestCachedCatalog ./internal/catalog` for the gated synthetic concurrency regressions.

### Exact indexed candidate retrieval (offline)

The pure ranking package exposes `NewIndexed(items)` and `IndexedEngine.Recommend(interests, limit)` for an immutable catalog snapshot. Construction validates and normalizes items using the full ranker, builds tag postings, and precomputes both cold-start order and personalized zero-overlap order. For a personalized top-K query, retrieve the union of all matching postings and the first K zero-overlap baseline items, then score and sort the union using the existing scorer and tie-break. This is exact, not an approximate top-K: an excluded item has zero overlap and at least K included baseline items already outrank it, and their interest boosts cannot decrease their scores. Cold-start queries copy a precomputed prefix.

For a sparse query, the number of scored candidates is at most K plus the number of distinct matching items (bounded by catalog size); a common tag can still require scoring the full catalog. Construction requires a complete validated snapshot, postings proportional to distinct item-tag pairs, and two sorted orders. Rebuild the index when the snapshot changes; it is safe for concurrent reads and does not share mutable response slices. The deterministic tests compare complete results with full sorting for 1,204 synthetic items, including sparse, common, unknown and normalized tags, ties, cold start and large limits. A sparse single-tag top-10 fixture scores at most 49 candidates. These are candidate-count and correctness assertions, not measured latency, throughput or database index performance.

Run `go test -race -count=10 -run TestIndexedRanking ./internal/ranking`. The index is an offline building block; the HTTP service, Redis snapshot path and PostgreSQL paged ranking are unchanged. Runtime reuse requires an explicit refresh and resource-budget policy.

## Verification

```sh
gofmt -l .
go vet ./...
go test -race -cover ./...
go build ./cmd/api
```

CI runs the same checks. See [roadmap](docs/roadmap.md) for incremental milestones and acceptance criteria.

## Layout

```text
frontend/          React feed, TypeScript API client, feed controller and tests
cmd/api/           HTTP server, timeouts and graceful shutdown
internal/ranking/  deterministic ranking, repository contract and recommendation service
internal/catalog/  in-memory and PostgreSQL repository adapters and tests
internal/events/   synthetic event writer and idempotency tests
internal/httpapi/  API handlers, request validation and contract tests
.github/workflows/ CI definition
```

## Design decisions

- Start as a small modular Go service, not a distributed system. Add dependencies only when a feature requires them.
- Prefer deterministic, inspectable scoring before introducing machine learning.
- Keep real user data and credentials out of the demo.
- Establish correctness and measurable baselines before optimizing or deploying.
