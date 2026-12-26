-- E-mail summaries of new articles. A user without a row receives none.
CREATE TABLE digest_settings (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    frequency TEXT NOT NULL CHECK (frequency IN ('daily', 'weekly')),
    hour SMALLINT NOT NULL CHECK (hour BETWEEN 0 AND 23),
    time_zone TEXT NOT NULL,
    language TEXT NOT NULL,
    next_at TIMESTAMPTZ NOT NULL,
    -- Articles that arrived up to this time have been reported.
    covered_until TIMESTAMPTZ NOT NULL,
    failures SMALLINT NOT NULL DEFAULT 0
);
CREATE INDEX digest_settings_next_idx ON digest_settings (next_at);
