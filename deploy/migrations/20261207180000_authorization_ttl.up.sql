-- Sessions inactive for longer than this many days are terminated
-- (account.setAuthorizationTTL, account.authorizations.authorization_ttl_days).
-- 180 days is Telegram's default; users without an account_settings row get it
-- from the sweeper's COALESCE.
ALTER TABLE public.account_settings
    ADD COLUMN IF NOT EXISTS authorization_ttl_days integer DEFAULT 180 NOT NULL;

ALTER TABLE public.account_settings
    DROP CONSTRAINT IF EXISTS account_settings_authorization_ttl_days_check;
ALTER TABLE public.account_settings
    ADD CONSTRAINT account_settings_authorization_ttl_days_check CHECK (authorization_ttl_days > 0);

-- The inactive-session sweep scans authorizations oldest activity first.
CREATE INDEX IF NOT EXISTS authorizations_active_at_idx ON public.authorizations (active_at);
