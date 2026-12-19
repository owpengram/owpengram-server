DROP INDEX IF EXISTS public.sticker_sets_creator_bot_idx;

ALTER TABLE public.sticker_sets
  DROP COLUMN IF EXISTS thumb_file_document_id,
  DROP COLUMN IF EXISTS creator_bot_id;
