-- Crypto payments are configured only in the admin panel (Economy > Crypto
-- payments, Advanced): the TELESRV_CRYPTOPAY_* settings other than the
-- wallet key and the checkout URL were removed from .env, so the panel row
-- holds the rest too. NULL = the built-in default.
--
-- The watch-only xpub mode was removed as well: the receiving key is always
-- the server wallet's (cryptopay_wallets). The xpub column below stays for
-- old rows but is no longer read or written.
ALTER TABLE public.cryptopay_settings
    ADD COLUMN IF NOT EXISTS explorer_url text,
    ADD COLUMN IF NOT EXISTS tokens text,
    ADD COLUMN IF NOT EXISTS invoice_ttl text,
    ADD COLUMN IF NOT EXISTS poll_interval text,
    ADD COLUMN IF NOT EXISTS late_window text;
