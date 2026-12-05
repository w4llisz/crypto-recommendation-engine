#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
if (( $# == 0 )); then
    echo 'Usage: events_migration_test.sh psql [connection arguments]' >&2
    exit 2
fi
# Use a disposable database with unused synthetic event and item IDs.
psql_cmd=("$@" -X -v ON_ERROR_STOP=1)
"${psql_cmd[@]}" < migrations/0001_catalog.sql
"${psql_cmd[@]}" < migrations/0002_events.sql
"${psql_cmd[@]}" <<'SQL'
INSERT INTO public.catalog_items (id, title, popularity, freshness)
VALUES ('event-test-item', 'Synthetic event target', 0.5, 0.5);
INSERT INTO public.behavior_events (event_id, item_id, event_type, received_at)
VALUES ('00000000-0000-4000-8000-000000000001', 'event-test-item', 'impression', '2026-01-01T00:00:00Z');
SQL
"${psql_cmd[@]}" < migrations/0002_events.sql
"${psql_cmd[@]}" <<'SQL'
-- Demonstrate that the primary key supports first-write-wins retries.
INSERT INTO public.behavior_events (event_id, item_id, event_type)
VALUES ('00000000-0000-4000-8000-000000000001', 'event-test-item', 'click')
ON CONFLICT (event_id) DO NOTHING;
INSERT INTO public.behavior_events (event_id, item_id, event_type)
VALUES ('00000000-0000-4000-8000-000000000002', 'event-test-item', 'click');
DO $$
BEGIN
    IF (SELECT count(*) FROM public.recommendation_schema_migrations WHERE version = 2) <> 1 THEN
        RAISE EXCEPTION 'Expected exactly one event migration record';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.behavior_events
        WHERE event_id = '00000000-0000-4000-8000-000000000001'
          AND item_id = 'event-test-item' AND event_type = 'impression'
          AND received_at = '2026-01-01T00:00:00Z'::timestamptz
    ) THEN
        RAISE EXCEPTION 'Migration or retry modified the original event';
    END IF;
    IF (SELECT count(*) FROM public.behavior_events WHERE item_id = 'event-test-item') <> 2 THEN
        RAISE EXCEPTION 'Expected two distinct events';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.behavior_events
        WHERE event_id = '00000000-0000-4000-8000-000000000002'
          AND event_type = 'click' AND received_at IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'Expected a click with a default receipt timestamp';
    END IF;
    BEGIN
        INSERT INTO public.behavior_events (event_id, item_id, event_type)
        VALUES ('00000000-0000-4000-8000-000000000001', 'event-test-item', 'impression');
        RAISE EXCEPTION 'Duplicate event ID was accepted';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO public.behavior_events (event_id, item_id, event_type)
        VALUES ('00000000-0000-4000-8000-000000000003', 'event-test-item', 'purchase');
        RAISE EXCEPTION 'Unsupported event type was accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO public.behavior_events (event_id, item_id, event_type)
        VALUES ('00000000-0000-4000-8000-000000000003', 'event-test-missing', 'click');
        RAISE EXCEPTION 'Unknown item was accepted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO public.behavior_events (event_id, item_id, event_type)
        VALUES ('00000000-0000-4000-8000-000000000003', 'event-test-item', NULL);
        RAISE EXCEPTION 'NULL event type was accepted';
    EXCEPTION WHEN not_null_violation THEN NULL;
    END;
    BEGIN
        DELETE FROM public.catalog_items WHERE id = 'event-test-item';
        RAISE EXCEPTION 'Referenced catalog item was deleted';
    EXCEPTION WHEN foreign_key_violation THEN NULL;
    END;
END;
$$;
SQL
echo 'Event migration checks passed'
