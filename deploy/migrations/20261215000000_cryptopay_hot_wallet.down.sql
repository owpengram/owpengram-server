DROP TABLE IF EXISTS public.cryptopay_sweeps;
DROP TABLE IF EXISTS public.cryptopay_checkouts;
DROP INDEX IF EXISTS public.cryptopay_invoices_checkout_idx;
ALTER TABLE public.cryptopay_invoices DROP COLUMN IF EXISTS checkout_id, DROP COLUMN IF EXISTS recipient_user_id;
ALTER TABLE public.cryptopay_settings
    DROP COLUMN IF EXISTS auto_sweep_min,
    DROP COLUMN IF EXISTS auto_sweep_to,
    DROP COLUMN IF EXISTS rates,
    DROP COLUMN IF EXISTS packages;
DROP TABLE IF EXISTS public.cryptopay_wallets;
