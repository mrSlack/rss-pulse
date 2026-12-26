-- Publication dates in the future kept articles at the top of every list. New dates are
-- checked when a feed is parsed; stored ones fall back to the time Pulse first saw the
-- article. Updating published_at also recomputes rank_key (trigger of migration 021).
UPDATE articles SET published_at = created_at
WHERE published_at > NOW() + INTERVAL '15 minutes';
