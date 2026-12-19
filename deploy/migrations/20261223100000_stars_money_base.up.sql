-- Bot API wave 3, money base (phase 0).
--
-- hold_until: what a bot or a channel earns from users stays pending until
-- this Unix time (TELESRV_STARS_EARNINGS_HOLD_DAYS after the payment). 0 means
-- available at once, which is what every row written before this migration
-- gets: no retroactive hold.
--
-- idempotency keys: every new Stars movement carries a unique key (the charge
-- id, or a key derived from it), so a retried or raced request finds the row
-- instead of moving Stars twice. Older rows keep NULL.

ALTER TABLE public.bot_stars_transactions
    ADD COLUMN hold_until integer DEFAULT 0 NOT NULL;
ALTER TABLE public.channel_stars_transactions
    ADD COLUMN hold_until integer DEFAULT 0 NOT NULL,
    ADD COLUMN idempotency_key text;
ALTER TABLE public.stars_transactions
    ADD COLUMN idempotency_key text;

-- bot_stars_transactions.invoice_key is already unique in practice: it is
-- written together with the bot_stars_payments primary key.
CREATE UNIQUE INDEX bot_stars_transactions_invoice_key_uidx
    ON public.bot_stars_transactions(invoice_key) WHERE invoice_key IS NOT NULL;
CREATE UNIQUE INDEX channel_stars_transactions_idempotency_uidx
    ON public.channel_stars_transactions(idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE UNIQUE INDEX stars_transactions_idempotency_uidx
    ON public.stars_transactions(idempotency_key) WHERE idempotency_key IS NOT NULL;

CREATE INDEX bot_stars_transactions_hold_idx
    ON public.bot_stars_transactions(bot_user_id, hold_until) WHERE hold_until > 0;
CREATE INDEX channel_stars_transactions_hold_idx
    ON public.channel_stars_transactions(channel_id, hold_until) WHERE hold_until > 0;
