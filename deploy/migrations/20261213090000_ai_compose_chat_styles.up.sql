-- Per-chat AI writing style (aicompose.setChatStyle, layer 234+). Clients get
-- it back as draftMessage(Empty).ai_style; it is kept apart from the draft
-- row because sending a message clears the draft but not the style.
CREATE TABLE IF NOT EXISTS ai_compose_chat_styles (
  user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  peer_type TEXT NOT NULL,
  peer_id BIGINT NOT NULL,
  tone_kind TEXT NOT NULL DEFAULT '',
  tone_default TEXT NOT NULL DEFAULT '',
  tone_id BIGINT NOT NULL DEFAULT 0,
  tone_access_hash BIGINT NOT NULL DEFAULT 0,
  tone_slug TEXT NOT NULL DEFAULT '',
  to_lang TEXT NOT NULL DEFAULT '',
  emojify BOOLEAN NOT NULL DEFAULT FALSE,
  proofread BOOLEAN NOT NULL DEFAULT FALSE,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, peer_type, peer_id),
  CHECK (peer_type <> ''),
  CHECK (peer_id > 0),
  CHECK (char_length(to_lang) <= 8),
  CHECK (char_length(tone_default) <= 64),
  CHECK (char_length(tone_slug) <= 64)
);
