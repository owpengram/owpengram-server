ALTER TABLE public.bot_api_webhooks
    DROP CONSTRAINT IF EXISTS bot_api_webhooks_ip_address_check,
    DROP CONSTRAINT IF EXISTS bot_api_webhooks_certificate_size_check,
    DROP COLUMN IF EXISTS ip_address,
    DROP COLUMN IF EXISTS certificate;
