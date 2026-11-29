-- Article likes and the stored Latest ranking key (see
-- docs/superpowers/specs/2026-11-28-likes-and-latest-design.md, "Data model").
--
-- articles.rank_key = ln(like_count + 1) + k * days, where days is the number of days
-- since the Unix epoch of LEAST(published_at, created_at) and k = ln(4/3): a like count
-- multiplies by 4/3 per day of age, so ordering by the key is time-invariant and can be
-- indexed. pulse_rank_key is the only place k appears. Changing k means redefining the
-- function and recomputing the keys of the 7-day window (the backfill statement below).

CREATE TABLE IF NOT EXISTS article_likes (
    user_id    BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    article_id BIGINT      NOT NULL REFERENCES articles(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, article_id)
);
CREATE INDEX IF NOT EXISTS article_likes_article_idx ON article_likes (article_id);

ALTER TABLE articles ADD COLUMN IF NOT EXISTS like_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE articles ADD COLUMN IF NOT EXISTS rank_key DOUBLE PRECISION;

CREATE OR REPLACE FUNCTION pulse_rank_key(like_count INTEGER, ranked_at TIMESTAMPTZ) RETURNS DOUBLE PRECISION
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
    SELECT ln(like_count + 1) + ln(4.0 / 3.0) * extract(epoch FROM ranked_at) / 86400
$$;

CREATE OR REPLACE FUNCTION articles_rank_key_trigger() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.rank_key := pulse_rank_key(NEW.like_count, LEAST(NEW.published_at, NEW.created_at));
    RETURN NEW;
END
$$;

DROP TRIGGER IF EXISTS articles_rank_key ON articles;
CREATE TRIGGER articles_rank_key
    BEFORE INSERT OR UPDATE OF published_at, created_at, like_count ON articles
    FOR EACH ROW EXECUTE FUNCTION articles_rank_key_trigger();

CREATE OR REPLACE FUNCTION article_likes_count_trigger() RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        UPDATE articles SET like_count = like_count + 1 WHERE id = NEW.article_id;
        RETURN NEW;
    END IF;
    UPDATE articles SET like_count = like_count - 1 WHERE id = OLD.article_id;
    RETURN OLD;
END
$$;

DROP TRIGGER IF EXISTS article_likes_count_insert ON article_likes;
CREATE TRIGGER article_likes_count_insert
    AFTER INSERT ON article_likes
    FOR EACH ROW EXECUTE FUNCTION article_likes_count_trigger();

DROP TRIGGER IF EXISTS article_likes_count_delete ON article_likes;
CREATE TRIGGER article_likes_count_delete
    AFTER DELETE ON article_likes
    FOR EACH ROW EXECUTE FUNCTION article_likes_count_trigger();

UPDATE articles SET rank_key = pulse_rank_key(like_count, LEAST(published_at, created_at))
WHERE published_at >= NOW() - INTERVAL '7 days' AND created_at >= NOW() - INTERVAL '7 days';
