\set ON_ERROR_STOP on
BEGIN;
-- Development fixtures only. Keep these values aligned with ranking.DemoCatalog.
-- Existing IDs are deliberately left untouched, including edited demo rows.
INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
VALUES
    ('btc-basics', 'Bitcoin: how transactions work', ARRAY['bitcoin', 'beginner'], 0.90, 0.60),
    ('eth-contracts', 'Introduction to Ethereum smart contracts', ARRAY['ethereum', 'development'], 0.75, 0.85),
    ('sol-consensus', 'Understanding Solana consensus', ARRAY['solana', 'development'], 0.70, 0.95),
    ('wallet-safety', 'Wallet security fundamentals', ARRAY['security', 'beginner'], 0.95, 0.80)
ON CONFLICT (id) DO NOTHING;
COMMIT;
