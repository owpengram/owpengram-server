-- wave3-small: the General topic (id 1) of a forum keeps its own title and
-- closed/hidden state. No row means "General", open and visible.
CREATE TABLE IF NOT EXISTS channel_forum_general_topics (
    channel_id bigint PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    title text NOT NULL DEFAULT 'General',
    closed boolean NOT NULL DEFAULT false,
    hidden boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
