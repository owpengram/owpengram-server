-- Crypto payments: the admin panel's runtime override of the receiver's
-- TELESRV_CRYPTOPAY_* settings (internal/app/cryptopay, admin wallet). One
-- row. A NULL column means "use the .env value"; a set one wins over .env.
-- Only public material is stored: xpub is an extended PUBLIC key, and the
-- server refuses private keys, xprv and seed phrases before saving.
CREATE TABLE IF NOT EXISTS public.cryptopay_settings (
    id smallint PRIMARY KEY DEFAULT 1,
    enabled boolean,
    xpub text,
    chains text,
    rpc_url text,
    confirmations text,
    version bigint NOT NULL DEFAULT 0,
    updated_by text NOT NULL DEFAULT '',
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT cryptopay_settings_single_row CHECK (id = 1)
);

-- The wallet page lists the payments still waiting for confirmations.
CREATE INDEX IF NOT EXISTS cryptopay_payments_status_idx ON public.cryptopay_payments (status);
