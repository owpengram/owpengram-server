-- One inbox = one email identity. Gmail ignores dots and "+tag" in the
-- local part, so "a.b.c@gmail.com", "abc+x@gmail.com" and "abc@googlemail.com"
-- are one inbox; a banned user re-registered by moving the dots of his
-- frozen account's address. Lookups and "already taken" checks now compare
-- owpg_email_canonical(...) instead of lower(...); the stored addresses stay
-- exactly as typed (codes are mailed to them and they are what is shown).
--
-- This function mirrors domain.CanonicalEmail rule for rule
-- (internal/domain/email_canonical.go; TestCanonicalEmailMatchesSQL keeps
-- them in step). It is IMMUTABLE because the indexes below use it: changing
-- its rules later needs a new migration that replaces it AND reindexes
-- users_signup_email_canonical_idx / account_passwords_login_email_canonical_idx.
--
-- No UNIQUE index on the canonical form: existing accounts that already share
-- one inbox (about a hundred groups on prod) stay as they are -- nothing is
-- merged, deleted or frozen here. The application picks one account per
-- inbox on sign-in (exact address first, then the oldest live account) and
-- refuses a new sign-up / email change into an inbox that is taken.
CREATE OR REPLACE FUNCTION public.owpg_email_canonical(email text)
RETURNS text
LANGUAGE sql
IMMUTABLE STRICT PARALLEL SAFE
AS $fn$
SELECT CASE
    WHEN s.local IS NULL OR s.local = '' OR s.dom = '' THEN s.e
    ELSE COALESCE(NULLIF(
        CASE
            WHEN s.dom = 'gmail.com' THEN replace(split_part(s.local, '+', 1), '.', '')
            WHEN s.dom IN (
                'outlook.com', 'hotmail.com', 'live.com', 'msn.com',
                'yandex.ru', 'yandex.com', 'yandex.by', 'yandex.kz', 'yandex.ua', 'ya.ru',
                'proton.me', 'protonmail.com', 'protonmail.ch', 'pm.me',
                'icloud.com', 'me.com', 'mac.com',
                'fastmail.com', 'fastmail.fm'
            ) THEN split_part(s.local, '+', 1)
            ELSE s.local
        END, ''), s.local) || '@' || s.dom
END
FROM (
    SELECT t.e,
           substring(t.e FROM '^(.*)@[^@]*$') AS local,
           CASE WHEN substring(t.e FROM '@([^@]*)$') = 'googlemail.com' THEN 'gmail.com'
                ELSE substring(t.e FROM '@([^@]*)$') END AS dom
    FROM (SELECT lower(btrim(email, E' \t\n\r\f\v')) AS e) t
) s
$fn$;

CREATE INDEX IF NOT EXISTS users_signup_email_canonical_idx
    ON public.users (public.owpg_email_canonical((signup_email)::text))
    WHERE ((signup_email)::text <> ''::text);

CREATE INDEX IF NOT EXISTS account_passwords_login_email_canonical_idx
    ON public.account_passwords (public.owpg_email_canonical((login_email)::text))
    WHERE ((login_email)::text <> ''::text);
