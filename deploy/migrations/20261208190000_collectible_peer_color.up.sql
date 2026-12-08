-- account.updateColor with inputPeerColorCollectible (ported from gramsrv
-- 20261203040001): the palette of the owned collectible gift, as JSON.
ALTER TABLE users ADD COLUMN IF NOT EXISTS color_collectible jsonb NOT NULL DEFAULT '{}'::jsonb;
