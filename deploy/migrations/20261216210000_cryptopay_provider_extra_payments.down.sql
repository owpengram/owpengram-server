DROP INDEX IF EXISTS public.cryptopay_provider_payments_open_idx;
ALTER TABLE public.cryptopay_provider_payments
    DROP COLUMN IF EXISTS resolution,
    DROP COLUMN IF EXISTS resolved_by,
    DROP COLUMN IF EXISTS resolved_at,
    DROP COLUMN IF EXISTS stars_credited,
    DROP COLUMN IF EXISTS note;
