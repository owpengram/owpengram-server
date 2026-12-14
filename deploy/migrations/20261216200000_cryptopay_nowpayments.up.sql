-- Crypto payments through a hosted provider (internal/app/cryptopay
-- provider.go, NOWPayments): the apps' checkout page sends the buyer to the
-- provider's invoice page, where any coin can be chosen; a signed IPN
-- callback (plus polling) tells the server when the payment finished, and the
-- Stars are credited through the same exactly-once path as the server
-- wallet's invoices.

-- Which path app checkouts use, and the provider's credentials. One row.
-- The API key and the IPN secret are sealed (AES-256-GCM) with the server
-- wallet key TELESRV_CRYPTOPAY_WALLET_KEY, like the wallet's recovery
-- phrase; *_hint keeps only a masked form ("abcd…wxyz") for the panel.
CREATE TABLE IF NOT EXISTS public.cryptopay_provider_settings (
    id smallint PRIMARY KEY DEFAULT 1,
    provider text NOT NULL DEFAULT '',
    nowpayments_api_key_sealed bytea,
    nowpayments_ipn_secret_sealed bytea,
    nowpayments_key_check text NOT NULL DEFAULT '',
    nowpayments_api_key_hint text NOT NULL DEFAULT '',
    nowpayments_ipn_secret_hint text NOT NULL DEFAULT '',
    nowpayments_sandbox boolean NOT NULL DEFAULT false,
    version bigint NOT NULL DEFAULT 0,
    updated_by text NOT NULL DEFAULT '',
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT cryptopay_provider_settings_single_row CHECK (id = 1)
);

-- A provider invoice is an ordinary cryptopay invoice (chain = provider,
-- asset USD, decimals 2, amount_raw = USD cents) with the provider's own
-- invoice id, hosted page and the payment that decided its status.
ALTER TABLE public.cryptopay_invoices
    ADD COLUMN IF NOT EXISTS provider text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS provider_invoice_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS provider_url text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS provider_sandbox boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS provider_payment_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS provider_status text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS pay_currency text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS actually_paid text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS outcome_amount text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS outcome_currency text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS cryptopay_invoices_provider_invoice_uniq
    ON public.cryptopay_invoices (provider, provider_invoice_id) WHERE provider_invoice_id <> '';
CREATE INDEX IF NOT EXISTS cryptopay_invoices_provider_poll_idx
    ON public.cryptopay_invoices (provider, created_at) WHERE provider <> '' AND status NOT IN ('credited','overpaid');

-- Every payment the provider reported for one of our invoices (a payment
-- per coin the buyer picked, repeated deposits as child payments).
CREATE TABLE IF NOT EXISTS public.cryptopay_provider_payments (
    provider text NOT NULL,
    payment_id text NOT NULL,
    invoice_id bigint NOT NULL REFERENCES public.cryptopay_invoices(id) ON DELETE CASCADE,
    parent_payment_id text NOT NULL DEFAULT '',
    status text NOT NULL,
    pay_currency text NOT NULL DEFAULT '',
    pay_amount text NOT NULL DEFAULT '',
    actually_paid text NOT NULL DEFAULT '',
    price_amount text NOT NULL DEFAULT '',
    price_currency text NOT NULL DEFAULT '',
    outcome_amount text NOT NULL DEFAULT '',
    outcome_currency text NOT NULL DEFAULT '',
    verified boolean NOT NULL DEFAULT false,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    checked_at timestamp with time zone,
    PRIMARY KEY (provider, payment_id)
);
CREATE INDEX IF NOT EXISTS cryptopay_provider_payments_invoice_idx ON public.cryptopay_provider_payments (invoice_id);
