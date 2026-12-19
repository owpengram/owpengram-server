ALTER TABLE bots ADD COLUMN IF NOT EXISTS inline_feedback boolean NOT NULL DEFAULT false;
UPDATE bots SET inline_feedback = inline_feedback_permille > 0;
ALTER TABLE bots DROP COLUMN IF EXISTS inline_feedback_permille;
