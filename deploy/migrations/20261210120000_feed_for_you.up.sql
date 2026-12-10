-- News feed "For You" (Layer 235-237: feed.getForYou, interests, like/dislike,
-- messages.reportFeedEvents).
--
-- Recommendations are ranked per request from public broadcast channels; these
-- tables only keep the per-account signals the ranking reads.

-- Interest categories chosen in the For You picker. A row means the account
-- answered the picker (an empty selection included).
CREATE TABLE IF NOT EXISTS public.feed_interests (
    user_id bigint PRIMARY KEY,
    category_ids integer[] NOT NULL DEFAULT '{}',
    updated_at integer NOT NULL DEFAULT 0
);

-- feed.likePost / feed.dislikePost: kind 1 = like, -1 = not interested.
CREATE TABLE IF NOT EXISTS public.feed_post_feedback (
    user_id bigint NOT NULL,
    channel_id bigint NOT NULL,
    msg_id integer NOT NULL,
    kind smallint NOT NULL,
    created_at integer NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, channel_id, msg_id)
);

-- Per-account channel affinity: likes, dislikes and engagement events add to
-- it; the stored score decays with a half-life applied on every write and read.
CREATE TABLE IF NOT EXISTS public.feed_channel_affinity (
    user_id bigint NOT NULL,
    channel_id bigint NOT NULL,
    score double precision NOT NULL DEFAULT 0,
    updated_at integer NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, channel_id)
);

-- Posts already sent to the account by feed.getForYou. A session is one
-- scroll: its posts never repeat; older sessions only lower a post's rank.
-- Rows older than the retention window are pruned on write.
CREATE TABLE IF NOT EXISTS public.feed_foryou_served (
    user_id bigint NOT NULL,
    channel_id bigint NOT NULL,
    msg_id integer NOT NULL,
    session_id bigint NOT NULL,
    served_at integer NOT NULL,
    PRIMARY KEY (user_id, channel_id, msg_id)
);

CREATE INDEX IF NOT EXISTS feed_foryou_served_user_time_idx
    ON public.feed_foryou_served (user_id, served_at DESC);
