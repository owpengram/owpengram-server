-- A provider payment beyond the one an invoice was credited for (the buyer
-- paid twice, or paid after the invoice was settled) is never credited
-- automatically: the operator credits it once (resolution 'credited',
-- Stars added for that payment) or marks it handled ('resolved', e.g.
-- refunded by hand). '' = not decided yet ("needs attention").
ALTER TABLE public.cryptopay_provider_payments
    ADD COLUMN IF NOT EXISTS resolution text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS resolved_by text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS resolved_at timestamp with time zone,
    ADD COLUMN IF NOT EXISTS stars_credited bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS note text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS cryptopay_provider_payments_open_idx
    ON public.cryptopay_provider_payments (provider, invoice_id)
    WHERE resolution = '' AND status IN ('finished', 'partially_paid');
