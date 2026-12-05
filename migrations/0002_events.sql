\set ON_ERROR_STOP on
BEGIN;
SET LOCAL lock_timeout = '10s';
SET LOCAL search_path = pg_catalog, public;
-- Use the same transaction-scoped lock as the catalog migration.
SELECT pg_advisory_xact_lock(726340, 1);
SELECT NOT EXISTS (
    SELECT 1 FROM public.recommendation_schema_migrations WHERE version = 2
) AS apply_0002 \gset
\if :apply_0002
CREATE TABLE public.behavior_events (
    event_id uuid PRIMARY KEY,
    item_id text NOT NULL REFERENCES public.catalog_items (id),
    event_type text NOT NULL CHECK (event_type IN ('impression', 'click')),
    received_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO public.recommendation_schema_migrations (version) VALUES (2);
\endif
COMMIT;
