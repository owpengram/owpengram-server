DROP INDEX IF EXISTS public.authorizations_active_at_idx;
ALTER TABLE public.account_settings
    DROP CONSTRAINT IF EXISTS account_settings_authorization_ttl_days_check;
ALTER TABLE public.account_settings
    DROP COLUMN IF EXISTS authorization_ttl_days;
