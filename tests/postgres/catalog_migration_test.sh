#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
if (( $# == 0 )); then
    echo 'Usage: catalog_migration_test.sh psql [connection arguments]' >&2
    exit 2
fi
# Run only against a fresh, disposable database. The sentinel is committed
# between migration runs so the second run must preserve existing data.
psql_cmd=("$@" -X -v ON_ERROR_STOP=1)
"${psql_cmd[@]}" < migrations/0001_catalog.sql
"${psql_cmd[@]}" <<'SQL'
INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
VALUES ('migration-test', 'Synthetic test content', ARRAY['test'], 0.5, 0.75);
SQL
"${psql_cmd[@]}" < migrations/0001_catalog.sql
"${psql_cmd[@]}" <<'SQL'
DO $$
BEGIN
    IF (SELECT count(*) FROM public.recommendation_schema_migrations WHERE version = 1) <> 1 THEN
        RAISE EXCEPTION 'Expected exactly one version record';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.catalog_items
        WHERE id = 'migration-test' AND title = 'Synthetic test content'
          AND tags = ARRAY['test'] AND popularity = 0.5 AND freshness = 0.75
    ) THEN
        RAISE EXCEPTION 'Migration rerun did not preserve the sentinel';
    END IF;
    BEGIN
        INSERT INTO public.catalog_items (id, title, popularity, freshness)
        VALUES ('migration-test', 'Duplicate', 0, 0);
        RAISE EXCEPTION 'Duplicate ID was accepted';
    EXCEPTION WHEN unique_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO public.catalog_items (id, title, popularity, freshness)
        VALUES ('invalid-score', 'Invalid', 1.01, 0);
        RAISE EXCEPTION 'Out-of-range popularity was accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO public.catalog_items (id, title, popularity, freshness)
        VALUES ('invalid-freshness', 'Invalid', 0, -0.01);
        RAISE EXCEPTION 'Out-of-range freshness was accepted';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
        VALUES ('null-tags', 'Invalid', NULL, 0, 0);
        RAISE EXCEPTION 'NULL tags were accepted';
    EXCEPTION WHEN not_null_violation THEN NULL;
    END;
END;
$$;
SQL
echo 'Catalog migration checks passed'
