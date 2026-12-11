-- The served log is a short-lived ranking hint: drop it rather than merge
-- the per-device rows back into one row per account.
DELETE FROM public.feed_foryou_served;

DROP INDEX IF EXISTS public.feed_foryou_served_device_time_idx;
ALTER TABLE public.feed_foryou_served DROP CONSTRAINT IF EXISTS feed_foryou_served_pkey;
ALTER TABLE public.feed_foryou_served
    ADD CONSTRAINT feed_foryou_served_pkey PRIMARY KEY (user_id, channel_id, msg_id);
ALTER TABLE public.feed_foryou_served DROP COLUMN IF EXISTS auth_key_id;
CREATE INDEX IF NOT EXISTS feed_foryou_served_user_time_idx
    ON public.feed_foryou_served (user_id, served_at DESC);
