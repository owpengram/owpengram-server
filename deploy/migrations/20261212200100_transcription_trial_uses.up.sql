-- Voice-to-text trial for accounts without Premium (messages.transcribeAudio,
-- app config transcribe_audio_trial_weekly_number): one row per account and
-- transcribed document inside the rolling 7-day window. A repeated request for
-- the same message inside the window is not counted again. Rows that left the
-- window are removed when the account transcribes again.
CREATE TABLE IF NOT EXISTS public.transcription_trial_uses (
    user_id bigint NOT NULL,
    document_id bigint NOT NULL,
    used_at integer NOT NULL,
    PRIMARY KEY (user_id, document_id)
);

CREATE INDEX IF NOT EXISTS transcription_trial_uses_user_used_at_idx
    ON public.transcription_trial_uses (user_id, used_at);
