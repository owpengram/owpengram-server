DROP TABLE IF EXISTS public.cryptopay_provider_payments;
DROP INDEX IF EXISTS public.cryptopay_invoices_provider_poll_idx;
DROP INDEX IF EXISTS public.cryptopay_invoices_provider_invoice_uniq;
ALTER TABLE public.cryptopay_invoices
    DROP COLUMN IF EXISTS provider,
    DROP COLUMN IF EXISTS provider_invoice_id,
    DROP COLUMN IF EXISTS provider_url,
    DROP COLUMN IF EXISTS provider_sandbox,
    DROP COLUMN IF EXISTS provider_payment_id,
    DROP COLUMN IF EXISTS provider_status,
    DROP COLUMN IF EXISTS pay_currency,
    DROP COLUMN IF EXISTS actually_paid,
    DROP COLUMN IF EXISTS outcome_amount,
    DROP COLUMN IF EXISTS outcome_currency;
DROP TABLE IF EXISTS public.cryptopay_provider_settings;
