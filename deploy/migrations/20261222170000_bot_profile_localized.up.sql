-- Bot API setMyName / setMyDescription / setMyShortDescription with a
-- language_code, MTProto bots.setBotInfo with lang_code: what one language
-- overrides. NULL = not set for that language (the default applies). The
-- default texts stay in users.first_name, users.about and bots.description.
CREATE TABLE IF NOT EXISTS public.bot_localized_info (
    bot_user_id bigint      NOT NULL REFERENCES public.bots (bot_user_id) ON DELETE CASCADE,
    lang_code   text        NOT NULL,
    name        text,
    about       text,
    description text,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_user_id, lang_code)
);

-- Bot API setMyDefaultAdministratorRights / MTProto
-- bots.setBot{Group,Broadcast}DefaultAdminRights: the admin rights a bot asks
-- for when it is added to a group (for_channels=false) or a channel (true).
-- rights is domain.ChannelAdminRights as JSON; no row = no rights requested.
CREATE TABLE IF NOT EXISTS public.bot_default_admin_rights (
    bot_user_id  bigint      NOT NULL REFERENCES public.bots (bot_user_id) ON DELETE CASCADE,
    for_channels boolean     NOT NULL,
    rights       jsonb       NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_user_id, for_channels)
);
