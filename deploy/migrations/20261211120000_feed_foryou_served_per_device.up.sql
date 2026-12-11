-- For You: keep the served log (and with it the scroll session) per device.
--
-- feed.getForYou never repeats a post inside a scroll session. Keyed by
-- account alone, an account signed in on two devices split one session
-- between them: what one device was served never reached the other, so the
-- two showed different feeds. auth_key_id is the permanent auth key the
-- session is bound to (never a rotating PFS temp key); 0 means "unknown"
-- (rows written before this migration, contexts without a key). Interests,
-- feedback and channel affinity stay per account.
--
-- Rows are still pruned per account by the retention window, which also
-- removes the rows of devices that were logged out.

ALTER TABLE public.feed_foryou_served
    ADD COLUMN IF NOT EXISTS auth_key_id bigint NOT NULL DEFAULT 0;

ALTER TABLE public.feed_foryou_served DROP CONSTRAINT IF EXISTS feed_foryou_served_pkey;
ALTER TABLE public.feed_foryou_served
    ADD CONSTRAINT feed_foryou_served_pkey PRIMARY KEY (user_id, auth_key_id, channel_id, msg_id);

DROP INDEX IF EXISTS public.feed_foryou_served_user_time_idx;
CREATE INDEX IF NOT EXISTS feed_foryou_served_device_time_idx
    ON public.feed_foryou_served (user_id, auth_key_id, served_at DESC);
