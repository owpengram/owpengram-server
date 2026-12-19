-- wave5-managed: managed bots (Bot API 9.6, MTProto bots.createBot).
--
-- can_manage_bots   user.bot_can_manage_bots: users may create bots managed
--                   by this bot (BotFather toggle, setMySettings).
-- manager_bot_id    userFull.bot_manager_id: the bot that manages this one;
--                   NULL for bots made in BotFather. No foreign key: a
--                   deleted manager leaves the bot owned by its user.
-- access_restricted bots.accessSettings.restricted.
-- access_user_ids   bots.accessSettings.add_users (at most 10, owner excluded).
ALTER TABLE bots ADD COLUMN IF NOT EXISTS can_manage_bots boolean NOT NULL DEFAULT false;
ALTER TABLE bots ADD COLUMN IF NOT EXISTS manager_bot_id bigint;
ALTER TABLE bots ADD COLUMN IF NOT EXISTS access_restricted boolean NOT NULL DEFAULT false;
ALTER TABLE bots ADD COLUMN IF NOT EXISTS access_user_ids bigint[] NOT NULL DEFAULT '{}';
ALTER TABLE bots DROP CONSTRAINT IF EXISTS bots_access_user_ids_limit;
ALTER TABLE bots ADD CONSTRAINT bots_access_user_ids_limit CHECK (cardinality(access_user_ids) <= 10);
CREATE INDEX IF NOT EXISTS bots_manager_bot_id_idx ON bots (manager_bot_id) WHERE manager_bot_id IS NOT NULL;
