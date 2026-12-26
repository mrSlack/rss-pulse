-- The audio or video file attached to an article (podcasts). Existing articles get it
-- when their feed is next downloaded.
ALTER TABLE articles
    ADD COLUMN enclosure_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN enclosure_type TEXT NOT NULL DEFAULT '';
ALTER TABLE blocked_feed_articles
    ADD COLUMN enclosure_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN enclosure_type TEXT NOT NULL DEFAULT '';
