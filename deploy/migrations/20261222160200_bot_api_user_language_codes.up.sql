-- User.language_code for the Bot API: the language the user's client sent
-- in initConnection, kept from the latest session.
CREATE TABLE IF NOT EXISTS bot_api_user_language_codes (
    user_id    bigint      PRIMARY KEY,
    lang_code  text        NOT NULL CHECK (lang_code <> '' AND length(lang_code) <= 35),
    updated_at timestamptz NOT NULL DEFAULT now()
);
