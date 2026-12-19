-- Bot API wave 5 (join request queries, Bot API 10.1 / MTProto Layer 226+).
--
-- bots.join_request_queries: the bot may be made a chat's guard bot
--   (user.bot_guard, Bot API supports_join_request_queries / setMySettings).
-- channel_guard_bots: the guard bot of a chat (channels.toggleJoinRequest
--   guard_bot, channelFull.guard_bot_id, Bot API ChatFullInfo.guard_bot).
-- chat_join_request_queries: one row per join request handed to a guard bot.
--   state: pending (no answer yet), web_app (the bot showed a mini app),
--   approved, declined, queued (left to the administrators), expired (no
--   answer in time; queued for the administrators).

ALTER TABLE public.bots ADD COLUMN IF NOT EXISTS join_request_queries boolean NOT NULL DEFAULT false;

CREATE TABLE public.channel_guard_bots (
    channel_id bigint PRIMARY KEY REFERENCES public.channels(id) ON DELETE CASCADE,
    bot_user_id bigint NOT NULL,
    updated_at integer NOT NULL,
    CONSTRAINT channel_guard_bots_shape_check CHECK (bot_user_id > 0 AND updated_at > 0)
);

CREATE TABLE public.chat_join_request_queries (
    id bigint PRIMARY KEY,
    channel_id bigint NOT NULL REFERENCES public.channels(id) ON DELETE CASCADE,
    user_id bigint NOT NULL,
    bot_user_id bigint NOT NULL,
    invite_hash text NOT NULL DEFAULT '',
    state text NOT NULL,
    web_app_url text NOT NULL DEFAULT '',
    date integer NOT NULL,
    answer_deadline integer NOT NULL,
    updated_at integer NOT NULL,
    CONSTRAINT chat_join_request_queries_shape_check CHECK (
        id <> 0 AND user_id > 0 AND bot_user_id > 0 AND date > 0
        AND state IN ('pending', 'web_app', 'approved', 'declined', 'queued', 'expired')
    )
);

CREATE INDEX chat_join_request_queries_requester_idx
    ON public.chat_join_request_queries (channel_id, user_id, date DESC, id DESC);
CREATE INDEX chat_join_request_queries_open_idx
    ON public.chat_join_request_queries (channel_id)
    WHERE state IN ('pending', 'web_app', 'queued');
