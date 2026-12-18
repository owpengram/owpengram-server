-- Per-day Bot API request counters, flushed by the gateway once a minute:
-- one row per bot, method, HTTP status and error marker (empty on success).
-- Lets the operator see which methods bots call and what they get back
-- (403 BOT_CANT_INITIATE, 429 flood limits, 404 unknown methods, ...).
CREATE TABLE IF NOT EXISTS public.bot_api_request_stats (
    day          date        NOT NULL,
    bot_user_id  bigint      NOT NULL,
    method       text        NOT NULL,
    status       integer     NOT NULL,
    error        text        NOT NULL DEFAULT '',
    count        bigint      NOT NULL DEFAULT 0,
    last_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (day, bot_user_id, method, status, error),
    CONSTRAINT bot_api_request_stats_method_len CHECK (octet_length(method) <= 64),
    CONSTRAINT bot_api_request_stats_error_len CHECK (octet_length(error) <= 64),
    CONSTRAINT bot_api_request_stats_count_nonneg CHECK (count >= 0)
);

CREATE INDEX IF NOT EXISTS bot_api_request_stats_bot_day_idx
    ON public.bot_api_request_stats (bot_user_id, day DESC);
