DROP INDEX IF EXISTS bots_manager_bot_id_idx;
ALTER TABLE bots DROP CONSTRAINT IF EXISTS bots_access_user_ids_limit;
ALTER TABLE bots DROP COLUMN IF EXISTS access_user_ids;
ALTER TABLE bots DROP COLUMN IF EXISTS access_restricted;
ALTER TABLE bots DROP COLUMN IF EXISTS manager_bot_id;
ALTER TABLE bots DROP COLUMN IF EXISTS can_manage_bots;
