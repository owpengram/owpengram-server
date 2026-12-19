DROP INDEX IF EXISTS public.channel_stars_transactions_hold_idx;
DROP INDEX IF EXISTS public.bot_stars_transactions_hold_idx;
DROP INDEX IF EXISTS public.stars_transactions_idempotency_uidx;
DROP INDEX IF EXISTS public.channel_stars_transactions_idempotency_uidx;
DROP INDEX IF EXISTS public.bot_stars_transactions_invoice_key_uidx;
ALTER TABLE public.stars_transactions DROP COLUMN IF EXISTS idempotency_key;
ALTER TABLE public.channel_stars_transactions DROP COLUMN IF EXISTS idempotency_key;
ALTER TABLE public.channel_stars_transactions DROP COLUMN IF EXISTS hold_until;
ALTER TABLE public.bot_stars_transactions DROP COLUMN IF EXISTS hold_until;
