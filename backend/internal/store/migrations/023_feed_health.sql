-- Consecutive failed refreshes of a source; a success resets it. The scheduler waits
-- longer after each failure, and the reader shows a feed that keeps failing.
ALTER TABLE feed_sources ADD COLUMN failure_count INTEGER NOT NULL DEFAULT 0;
UPDATE feed_sources SET failure_count = 1 WHERE last_error IS NOT NULL;
