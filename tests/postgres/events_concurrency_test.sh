#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
if (( $# == 0 )); then
    echo 'Usage: events_concurrency_test.sh psql [connection arguments]' >&2
    exit 2
fi
# Run only on a disposable database with unused concurrency-test IDs.
psql_cmd=("$@" -X -qAt -v ON_ERROR_STOP=1)
"${psql_cmd[@]}" < migrations/0001_catalog.sql
"${psql_cmd[@]}" < migrations/0002_events.sql
"${psql_cmd[@]}" <<'SQL'
SET statement_timeout = '15s';
INSERT INTO public.catalog_items (id, title, popularity, freshness)
VALUES ('event-concurrency-item', 'Synthetic concurrency target', 0.5, 0.5);
SQL
workdir=$(mktemp -d)
trap 'rm -rf "$workdir"' EXIT

# Hold the first write uncommitted until both retries are waiting on locks.
# Observe the database rather than assuming a fixed sleep creates contention.
"${psql_cmd[@]}" >"$workdir/leader.log" 2>&1 <<'SQL' &
SET application_name = 'event-concurrency-leader';
SET statement_timeout = '25s';
BEGIN ISOLATION LEVEL READ COMMITTED;
INSERT INTO public.behavior_events (event_id, item_id, event_type, received_at)
VALUES ('00000000-0000-4000-8000-000000000101', 'event-concurrency-item', 'impression', '2026-01-01T00:00:00Z');
DO $leader$
-- event-concurrency-leader-ready
DECLARE deadline timestamptz := clock_timestamp() + interval '15 seconds';
BEGIN
    LOOP
        PERFORM pg_stat_clear_snapshot();
        EXIT WHEN (SELECT count(*) FROM pg_stat_activity
            WHERE datname = current_database()
              AND application_name IN ('event-concurrency-retry', 'event-concurrency-conflict')
              AND query LIKE 'WITH inserted AS (%'
              AND wait_event_type = 'Lock'
              AND cardinality(pg_blocking_pids(pid)) > 0) = 2;
        IF clock_timestamp() >= deadline THEN
            RAISE EXCEPTION 'Both concurrent inserts did not block before the deadline';
        END IF;
        PERFORM pg_sleep(0.05);
    END LOOP;
END;
$leader$;
COMMIT;
SQL
leader_pid=$!

worker() {
    "${psql_cmd[@]}" -v "worker_name=$1" -v "event_type=$2" <<'SQL'
SET application_name = :'worker_name';
SET statement_timeout = '25s';
SET lock_timeout = '20s';
DO $wait$
DECLARE deadline timestamptz := clock_timestamp() + interval '10 seconds';
BEGIN
    LOOP
        PERFORM pg_stat_clear_snapshot();
        EXIT WHEN EXISTS (SELECT 1 FROM pg_stat_activity
            WHERE datname = current_database()
              AND application_name = 'event-concurrency-leader'
              AND state = 'active'
              AND query LIKE 'DO $leader$%event-concurrency-leader-ready%');
        IF clock_timestamp() >= deadline THEN
            RAISE EXCEPTION 'Leader did not reach the contention barrier';
        END IF;
        PERFORM pg_sleep(0.05);
    END LOOP;
END;
$wait$;
BEGIN ISOLATION LEVEL READ COMMITTED;
-- A separate SELECT must see the winner committed while this insert waited.
WITH inserted AS (
    INSERT INTO public.behavior_events (event_id, item_id, event_type)
    VALUES ('00000000-0000-4000-8000-000000000101', 'event-concurrency-item', :'event_type')
    ON CONFLICT (event_id) DO NOTHING RETURNING event_id
)
SELECT count(*) = 1 AS inserted FROM inserted \gset
\if :inserted
    COMMIT;
    \echo created
\else
    SELECT item_id = 'event-concurrency-item' AND event_type = :'event_type' AS same
    FROM public.behavior_events
    WHERE event_id = '00000000-0000-4000-8000-000000000101' FOR SHARE \gset
    \if :same
        COMMIT;
        \echo duplicate
    \else
        ROLLBACK;
        \echo conflict
    \endif
\endif
SQL
}
worker event-concurrency-retry impression >"$workdir/retry.log" 2>&1 &
retry_pid=$!
worker event-concurrency-conflict click >"$workdir/conflict.log" 2>&1 &
conflict_pid=$!

failed=0
for pid in "$leader_pid" "$retry_pid" "$conflict_pid"; do
    wait "$pid" || failed=1
done
if (( failed )) || [[ $(cat "$workdir/retry.log") != duplicate || $(cat "$workdir/conflict.log") != conflict ]]; then
    cat "$workdir/leader.log" "$workdir/retry.log" "$workdir/conflict.log" >&2
    echo 'Concurrent event outcomes did not match expectations' >&2
    exit 1
fi
"${psql_cmd[@]}" <<'SQL'
SET statement_timeout = '15s';
DO $$
BEGIN
    IF (SELECT count(*) FROM public.behavior_events WHERE item_id = 'event-concurrency-item') <> 1 OR NOT EXISTS (
        SELECT 1 FROM public.behavior_events
        WHERE event_id = '00000000-0000-4000-8000-000000000101'
          AND item_id = 'event-concurrency-item' AND event_type = 'impression'
          AND received_at = '2026-01-01T00:00:00Z'::timestamptz
    ) THEN
        RAISE EXCEPTION 'Concurrent retries did not preserve the original event';
    END IF;
END;
$$;
SQL
echo 'Concurrent event SQL checks passed'
