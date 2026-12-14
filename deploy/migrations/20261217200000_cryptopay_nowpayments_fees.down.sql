ALTER TABLE public.cryptopay_provider_settings
    DROP COLUMN IF EXISTS nowpayments_merchant_pays_fee,
    DROP COLUMN IF EXISTS nowpayments_payout_currency;
