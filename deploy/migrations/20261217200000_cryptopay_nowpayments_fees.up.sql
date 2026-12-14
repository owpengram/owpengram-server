-- NOWPayments fees and payout currency (admin panel > Crypto payments >
-- Payment provider).
--
-- nowpayments_merchant_pays_fee: false (the default) = the buyer pays
-- NOWPayments' network and service fees on top of the price (the invoice's
-- is_fee_paid_by_user = true, and the minimum payment is measured the same
-- way); true = they come out of the payout.
-- nowpayments_payout_currency: the account's payout currency used to measure
-- the minimum payment ('' = the server's default, usdtsol).
ALTER TABLE public.cryptopay_provider_settings
    ADD COLUMN IF NOT EXISTS nowpayments_merchant_pays_fee boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS nowpayments_payout_currency text NOT NULL DEFAULT '';
