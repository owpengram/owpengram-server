-- Server statistics history for the admin Overview (internal/app/serverstats).
--
-- Until now the Overview recomputed a 30-day window from the raw tables on
-- every refresh and kept nothing: no peak online, no real per-day active
-- users, nothing older than 30 days. The live server now samples and rolls up
-- into these tables, and they are kept for good.

-- One row per UTC day. Columns that only the live sampler can know (peak
-- online, active users, calls) are NULL for days before it existed; the rest
-- are backfilled from the raw tables on first start.
CREATE TABLE IF NOT EXISTS public.server_stats_daily (
    day date PRIMARY KEY,
    -- Highest "online now" (accounts seen in the last 5 minutes) of the day.
    peak_online integer,
    peak_online_at timestamp with time zone,
    -- Distinct accounts seen during the day (server_stats_active_users).
    active_users integer,
    new_accounts integer DEFAULT 0 NOT NULL,
    new_bots integer DEFAULT 0 NOT NULL,
    new_groups integer DEFAULT 0 NOT NULL,
    new_channels integer DEFAULT 0 NOT NULL,
    private_messages integer DEFAULT 0 NOT NULL,
    group_messages integer DEFAULT 0 NOT NULL,
    channel_posts integer DEFAULT 0 NOT NULL,
    photos integer DEFAULT 0 NOT NULL,
    documents integer DEFAULT 0 NOT NULL,
    -- Bytes of newly stored media blobs (storage growth).
    media_bytes bigint DEFAULT 0 NOT NULL,
    calls integer,
    calls_answered integer,
    group_calls integer DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

-- Who was active on which UTC day: the source of server_stats_daily.active_users
-- (users.last_seen_at alone is overwritten every day).
CREATE TABLE IF NOT EXISTS public.server_stats_active_users (
    day date NOT NULL,
    user_id bigint NOT NULL,
    PRIMARY KEY (day, user_id)
);

-- "Online now" once a minute, for the intraday chart.
CREATE TABLE IF NOT EXISTS public.server_stats_online_samples (
    sampled_at timestamp with time zone PRIMARY KEY,
    online integer NOT NULL
);

-- Per-day message counts scan by date; without these they read the whole table.
CREATE INDEX IF NOT EXISTS private_messages_message_date_idx ON public.private_messages (message_date);
CREATE INDEX IF NOT EXISTS channel_messages_message_date_idx ON public.channel_messages (message_date);
