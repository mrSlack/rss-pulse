-- Personal rules, applied to new articles of the user's subscriptions when they are
-- stored: hide them, mark them read, or save them for later. A rule can be limited to
-- one subscription.
CREATE TABLE user_rules (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    feed_id BIGINT REFERENCES user_feeds(id) ON DELETE CASCADE,
    term TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('hide', 'read', 'save')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE NULLS NOT DISTINCT (user_id, feed_id, term, action)
);
CREATE INDEX user_rules_feed_idx ON user_rules (feed_id) WHERE feed_id IS NOT NULL;

-- Hidden articles are also marked read, so unread counters need no extra condition.
ALTER TABLE user_article_states ADD COLUMN is_hidden BOOLEAN NOT NULL DEFAULT FALSE;
