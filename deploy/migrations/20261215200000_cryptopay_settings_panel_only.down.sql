ALTER TABLE public.cryptopay_settings
    DROP COLUMN IF EXISTS explorer_url,
    DROP COLUMN IF EXISTS tokens,
    DROP COLUMN IF EXISTS invoice_ttl,
    DROP COLUMN IF EXISTS poll_interval,
    DROP COLUMN IF EXISTS late_window;
