-- BotFather /setinlinefeedback: when enabled, a Bot API bot gets
-- chosen_inline_result after a user sends one of its inline results.
ALTER TABLE bots ADD COLUMN IF NOT EXISTS inline_feedback boolean NOT NULL DEFAULT false;
