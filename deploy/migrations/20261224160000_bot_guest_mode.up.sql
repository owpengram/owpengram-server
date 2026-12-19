-- Bot API wave 5: guest mode for bots (wave5-guest, Bot API 10.0).
--
-- bots.guest_chat: the bot's guest mode switch (user.bot_guestchat,
--   Bot API supports_guest_queries / setMySettings).
-- bot_guest_queries: one row per guest query, i.e. one guest bot mentioned in
--   one user message in a chat the bot is not a member of. The bot answers it
--   once (messages.setBotGuestChatResult / answerGuestQuery) before
--   expires_at. peer_* is the chat as the calling user sees it (the other user
--   of a private chat, or the supergroup) and message_id is the calling
--   user's message there (the caller's own box id in a private chat).
--   answered_at is set when the answer is taken; the row is kept until it
--   expires so a second answer is refused like an unknown one.
-- bot_api_updates needs no change: since 20261224100000 it accepts any event
--   kind, guest_message included.

ALTER TABLE public.bots
    ADD COLUMN guest_chat boolean DEFAULT false NOT NULL;

CREATE TABLE public.bot_guest_queries (
    query_id bigint PRIMARY KEY,
    bot_user_id bigint NOT NULL,
    caller_user_id bigint NOT NULL,
    peer_type character varying(16) NOT NULL,
    peer_id bigint NOT NULL,
    message_id integer NOT NULL,
    reply_to_message_id integer DEFAULT 0 NOT NULL,
    date integer NOT NULL,
    expires_at integer NOT NULL,
    answered_at integer DEFAULT 0 NOT NULL,
    CONSTRAINT bot_guest_queries_shape_check CHECK (
        query_id <> 0 AND bot_user_id > 0 AND caller_user_id > 0 AND
        bot_user_id <> caller_user_id AND
        peer_type IN ('user', 'channel') AND peer_id > 0 AND message_id > 0 AND
        reply_to_message_id >= 0 AND date > 0 AND expires_at > date AND answered_at >= 0)
);

CREATE INDEX bot_guest_queries_expires_at_idx ON public.bot_guest_queries (expires_at);
