-- BotFather /setinlinefeedback is a probability, as in Telegram: the share of
-- chosen inline results a bot is told about, in thousandths (0 = disabled,
-- 1000 = every result). It replaces the wave 2 on/off column.
ALTER TABLE bots ADD COLUMN IF NOT EXISTS inline_feedback_permille smallint NOT NULL DEFAULT 0
    CHECK (inline_feedback_permille BETWEEN 0 AND 1000);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.columns
               WHERE table_schema = current_schema() AND table_name = 'bots' AND column_name = 'inline_feedback') THEN
        UPDATE bots SET inline_feedback_permille = 1000 WHERE inline_feedback AND inline_feedback_permille = 0;
        ALTER TABLE bots DROP COLUMN inline_feedback;
    END IF;
END $$;
