-- News feed (Layer 235-237).
--
-- channel.in_news is per viewer: a news-only subscription follows a broadcast
-- channel in the feed without keeping it in the chat list. It is stored apart
-- from channel_members so no membership invariant (counts, fanout, admin log,
-- dialogs) changes for it.
CREATE TABLE IF NOT EXISTS public.channel_news_subscriptions (
    user_id bigint NOT NULL,
    channel_id bigint NOT NULL,
    subscribed_at integer NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, channel_id)
);

CREATE INDEX IF NOT EXISTS channel_news_subscriptions_channel_idx
    ON public.channel_news_subscriptions (channel_id);

-- feedSettings of one account. filter_ids empty = every member broadcast channel.
CREATE TABLE IF NOT EXISTS public.feed_settings (
    user_id bigint PRIMARY KEY,
    exclude_archive boolean NOT NULL DEFAULT false,
    open_added boolean NOT NULL DEFAULT false,
    expanded_view boolean NOT NULL DEFAULT false,
    filter_ids integer[] NOT NULL DEFAULT '{}',
    translate_to_lang text NOT NULL DEFAULT '',
    do_not_translate_langs text[] NOT NULL DEFAULT '{}',
    updated_at timestamp with time zone NOT NULL DEFAULT now()
);

-- Feed read mark (feed.readFeed), one per feed filter.
CREATE TABLE IF NOT EXISTS public.feed_read_state (
    user_id bigint NOT NULL,
    filter_id integer NOT NULL,
    position_date integer NOT NULL,
    channel_id bigint NOT NULL,
    msg_id integer NOT NULL,
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, filter_id)
);

-- Channels hidden from the account's feed (feed.setChannelHidden).
CREATE TABLE IF NOT EXISTS public.feed_hidden_channels (
    user_id bigint NOT NULL,
    channel_id bigint NOT NULL,
    hidden_at integer NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, channel_id)
);
