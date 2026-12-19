-- Bot API wave 4: Telegram Business connected bots (wave4-business).
--
-- business_bot_connections: the Bot API BusinessConnection, one row per
--   (business account, bot). The row stays after the owner disconnects the
--   bot (enabled = false), so getBusinessConnection keeps answering and a
--   reconnect gets the same connection_id back.
-- business_bot_messages: messages of a business account's chats its bot saw
--   (business_message) or sent. Used for deleted_business_messages (which
--   chat a deleted id was in), sender_business_bot and the delete rights.
-- business_bot_stories: stories a bot posted for a business account; a bot
--   may edit or delete only those.
-- bot_api_updates: the four business update kinds join the event kinds. When
--   the kind check still lists every kind, the business kinds are added to
--   its current definition (other kinds are kept). When it already accepts
--   any event kind (20261224100000), nothing is changed.

CREATE TABLE public.business_bot_connections (
    connection_id character varying(64) PRIMARY KEY,
    owner_user_id bigint NOT NULL,
    bot_user_id bigint NOT NULL,
    rights jsonb DEFAULT '{}'::jsonb NOT NULL,
    enabled boolean NOT NULL,
    date integer NOT NULL,
    updated_at integer NOT NULL,
    CONSTRAINT business_bot_connections_pair_key UNIQUE (owner_user_id, bot_user_id),
    CONSTRAINT business_bot_connections_shape_check CHECK (
        connection_id <> '' AND owner_user_id > 0 AND bot_user_id > 0 AND
        owner_user_id <> bot_user_id AND date > 0 AND updated_at > 0)
);

CREATE TABLE public.business_bot_messages (
    owner_user_id bigint NOT NULL,
    message_id integer NOT NULL,
    peer_user_id bigint NOT NULL,
    bot_user_id bigint NOT NULL,
    connection_id character varying(64) NOT NULL,
    outgoing boolean NOT NULL,
    sent_by_bot boolean NOT NULL,
    date integer NOT NULL,
    PRIMARY KEY (owner_user_id, message_id),
    CONSTRAINT business_bot_messages_shape_check CHECK (
        owner_user_id > 0 AND message_id > 0 AND peer_user_id > 0 AND bot_user_id > 0 AND
        connection_id <> '' AND date > 0 AND (outgoing OR NOT sent_by_bot))
);

CREATE TABLE public.business_bot_stories (
    owner_user_id bigint NOT NULL,
    story_id integer NOT NULL,
    bot_user_id bigint NOT NULL,
    connection_id character varying(64) NOT NULL,
    date integer NOT NULL,
    PRIMARY KEY (owner_user_id, story_id),
    CONSTRAINT business_bot_stories_shape_check CHECK (
        owner_user_id > 0 AND story_id > 0 AND bot_user_id > 0 AND connection_id <> '' AND date > 0)
);

DO $$
DECLARE
    kind_def text;
    shape_def text;
    new_kind_def text;
    new_shape_def text;
    added text := '''business_connection''::character varying, ''business_message''::character varying, '
        || '''edited_business_message''::character varying, ''deleted_business_messages''::character varying, ';
BEGIN
    SELECT pg_get_constraintdef(oid) INTO kind_def FROM pg_constraint
        WHERE conname = 'bot_api_updates_kind_check' AND conrelid = 'public.bot_api_updates'::regclass;
    SELECT pg_get_constraintdef(oid) INTO shape_def FROM pg_constraint
        WHERE conname = 'bot_api_updates_callback_shape_check' AND conrelid = 'public.bot_api_updates'::regclass;
    IF kind_def IS NULL OR shape_def IS NULL THEN
        RAISE EXCEPTION 'bot_api_updates kind constraints not found';
    END IF;
    -- A kind check that already accepts any event kind (event_payload set,
    -- 20261224100000_bot_api_widget_queries) needs nothing: the business
    -- kinds are event rows. Only the older explicit list is extended here.
    IF position('event_payload' IN kind_def) > 0 OR position('business_connection' IN kind_def) > 0 THEN
        RETURN;
    END IF;
    new_kind_def := replace(kind_def, 'ARRAY[''message''::character varying', 'ARRAY[' || added || '''message''::character varying');
    new_shape_def := replace(shape_def, 'ARRAY[''my_chat_member''::character varying', 'ARRAY[' || added || '''my_chat_member''::character varying');
    IF new_kind_def = kind_def OR new_shape_def = shape_def THEN
        RAISE EXCEPTION 'unexpected bot_api_updates kind constraint shape: % / %', kind_def, shape_def;
    END IF;
    EXECUTE 'ALTER TABLE public.bot_api_updates DROP CONSTRAINT bot_api_updates_kind_check, '
        || 'DROP CONSTRAINT bot_api_updates_callback_shape_check';
    EXECUTE 'ALTER TABLE public.bot_api_updates ADD CONSTRAINT bot_api_updates_kind_check ' || new_kind_def
        || ', ADD CONSTRAINT bot_api_updates_callback_shape_check ' || new_shape_def;
END
$$;
