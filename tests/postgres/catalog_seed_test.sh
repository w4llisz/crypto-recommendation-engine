#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
if (( $# == 0 )); then
    echo 'Usage: catalog_seed_test.sh psql [connection arguments]' >&2
    exit 2
fi
# Run only against a disposable database. This test commits and edits fixtures.
psql_cmd=("$@" -X -v ON_ERROR_STOP=1)
"${psql_cmd[@]}" < migrations/0001_catalog.sql
"${psql_cmd[@]}" <<'SQL'
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM public.catalog_items
        WHERE id IN ('btc-basics', 'eth-contracts', 'sol-consensus', 'wallet-safety', 'seed-test-other')
    ) THEN
        RAISE EXCEPTION 'Seed test requires unused fixture IDs';
    END IF;
END;
$$;
INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
VALUES ('seed-test-other', 'Unrelated synthetic content', ARRAY['other'], 0.1, 0.2);
SQL
"${psql_cmd[@]}" < fixtures/catalog_demo.sql
"${psql_cmd[@]}" < fixtures/catalog_demo.sql
"${psql_cmd[@]}" <<'SQL'
DO $$
BEGIN
    IF EXISTS (
        SELECT * FROM (VALUES
            ('btc-basics', 'Bitcoin: how transactions work', ARRAY['bitcoin', 'beginner'], 0.90::double precision, 0.60::double precision),
            ('eth-contracts', 'Introduction to Ethereum smart contracts', ARRAY['ethereum', 'development'], 0.75::double precision, 0.85::double precision),
            ('sol-consensus', 'Understanding Solana consensus', ARRAY['solana', 'development'], 0.70::double precision, 0.95::double precision),
            ('wallet-safety', 'Wallet security fundamentals', ARRAY['security', 'beginner'], 0.95::double precision, 0.80::double precision)
        ) AS expected(id, title, tags, popularity, freshness)
        EXCEPT
        SELECT id, title, tags, popularity, freshness FROM public.catalog_items
    ) THEN
        RAISE EXCEPTION 'Seed fixtures missing or incorrect after repeated application';
    END IF;
END;
$$;
UPDATE public.catalog_items
SET title = 'Edited synthetic content', tags = ARRAY['edited'], popularity = 0.2, freshness = 0.3
WHERE id = 'btc-basics';
DELETE FROM public.catalog_items WHERE id = 'sol-consensus';
SQL
"${psql_cmd[@]}" < fixtures/catalog_demo.sql
"${psql_cmd[@]}" <<'SQL'
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM public.catalog_items WHERE id = 'btc-basics'
          AND title = 'Edited synthetic content' AND tags = ARRAY['edited']
          AND popularity = 0.2 AND freshness = 0.3
    ) THEN
        RAISE EXCEPTION 'Seed overwrote an existing fixture';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.catalog_items WHERE id = 'seed-test-other'
          AND title = 'Unrelated synthetic content' AND tags = ARRAY['other']
          AND popularity = 0.1 AND freshness = 0.2
    ) THEN
        RAISE EXCEPTION 'Seed changed an unrelated row';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.catalog_items WHERE id = 'sol-consensus'
          AND title = 'Understanding Solana consensus' AND tags = ARRAY['solana', 'development']
          AND popularity = 0.70 AND freshness = 0.95
    ) THEN
        RAISE EXCEPTION 'Seed did not restore a missing fixture';
    END IF;
END;
$$;
SQL
echo 'Catalog seed checks passed'
