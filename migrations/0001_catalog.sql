\set ON_ERROR_STOP on
BEGIN;
-- Serialize migration runners and keep DDL and version bookkeeping atomic.
SET LOCAL lock_timeout = '10s';
SET LOCAL search_path = pg_catalog, public;
SELECT pg_advisory_xact_lock(726340, 1);
CREATE TABLE IF NOT EXISTS public.recommendation_schema_migrations (
    version integer PRIMARY KEY CHECK (version > 0),
    applied_at timestamptz NOT NULL DEFAULT now()
);
SELECT NOT EXISTS (
    SELECT 1 FROM public.recommendation_schema_migrations WHERE version = 1
) AS apply_0001 \gset
\if :apply_0001
CREATE TABLE public.catalog_items (
    id text PRIMARY KEY CHECK (id <> '' AND id = btrim(id)),
    title text NOT NULL CHECK (btrim(title) <> ''),
    tags text[] NOT NULL DEFAULT '{}',
    popularity double precision NOT NULL CHECK (popularity >= 0 AND popularity <= 1),
    freshness double precision NOT NULL CHECK (freshness >= 0 AND freshness <= 1)
);
INSERT INTO public.recommendation_schema_migrations (version) VALUES (1);
\endif
COMMIT;
