-- Bot API setMyCommands / bots.setBotCommands with a scope other than the
-- default one or with a language_code: one command list per (scope, language)
-- bucket. The default bucket (default scope, no language) stays in
-- bots.commands. scope is domain.BotCommandScope.Key(), e.g.
-- 'all_private_chats', 'chat:user:42', 'chat_member:channel:7:42'.
CREATE TABLE IF NOT EXISTS public.bot_scoped_commands (
    bot_user_id bigint NOT NULL REFERENCES public.bots (bot_user_id) ON DELETE CASCADE,
    scope       text   NOT NULL,
    lang_code   text   NOT NULL DEFAULT '',
    commands    jsonb  NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_user_id, scope, lang_code)
);

-- Bot API setChatMenuButton with chat_id / bots.setBotMenuButton with user_id:
-- the menu button of one user's private chat with the bot. No row = the
-- bot-wide button in bots.menu_button_*.
CREATE TABLE IF NOT EXISTS public.bot_user_menu_buttons (
    bot_user_id      bigint       NOT NULL REFERENCES public.bots (bot_user_id) ON DELETE CASCADE,
    user_id          bigint       NOT NULL,
    menu_button_type smallint     NOT NULL,
    menu_button_text varchar(64)  NOT NULL DEFAULT '',
    menu_button_url  varchar(512) NOT NULL DEFAULT '',
    updated_at       timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (bot_user_id, user_id)
);
