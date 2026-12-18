-- setWebhook certificate (a self-signed public key certificate the deliveries
-- trust) and ip_address (dialled instead of resolving the URL host).
ALTER TABLE public.bot_api_webhooks
    ADD COLUMN certificate bytea,
    ADD COLUMN ip_address text NOT NULL DEFAULT '',
    ADD CONSTRAINT bot_api_webhooks_certificate_size_check CHECK (certificate IS NULL OR length(certificate) <= 65536),
    ADD CONSTRAINT bot_api_webhooks_ip_address_check CHECK (length(ip_address) <= 64);
