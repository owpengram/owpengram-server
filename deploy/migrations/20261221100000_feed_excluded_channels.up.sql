-- Channels an operator took out of the For You feed. The channel itself keeps
-- working; it is only never recommended.
CREATE TABLE IF NOT EXISTS public.feed_excluded_channels (
    channel_id  bigint PRIMARY KEY,
    excluded_at timestamptz NOT NULL DEFAULT now()
);
