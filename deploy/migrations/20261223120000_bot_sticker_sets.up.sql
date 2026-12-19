-- Bot API wave 3 "stickers": sticker sets created by bots
-- (createNewStickerSet) and custom set thumbnails (setStickerSetThumbnail /
-- stickers.setStickerSetThumb).
--
-- creator_bot_id: the bot that created the set for creator_user_id; only that
-- bot may edit the set through the Bot API. 0 = made by a user or seeded.
-- thumb_file_document_id: a thumbnail file (100x100 WebP, TGS or WebM) that
-- clients download as inputStickerSetThumb. 0 = the first sticker is the icon.
ALTER TABLE public.sticker_sets
  ADD COLUMN IF NOT EXISTS creator_bot_id bigint DEFAULT 0 NOT NULL,
  ADD COLUMN IF NOT EXISTS thumb_file_document_id bigint DEFAULT 0 NOT NULL;

CREATE INDEX IF NOT EXISTS sticker_sets_creator_bot_idx
  ON public.sticker_sets USING btree (creator_bot_id)
  WHERE (creator_bot_id <> 0 AND deleted = false);

-- Repair: until now every edit of a user-made set (rename, reorder, add,
-- remove) re-registered storage references only for the documents that edit
-- touched, so the other stickers of the set lost their sticker_set reference
-- and could be marked orphaned for the storage sweep. Register every sticker
-- of every live set again and clear the orphan mark of those documents.
INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT 'document', d.id, 'sticker_set', 'stickerset:' || s.id::text
FROM public.sticker_sets s
CROSS JOIN LATERAL jsonb_array_elements_text(
  CASE WHEN jsonb_typeof(s.document_ids) = 'array' THEN s.document_ids ELSE '[]'::jsonb END
) AS e(doc_id)
JOIN public.documents d
  ON d.id = CASE WHEN e.doc_id ~ '^-?[0-9]{1,18}$' THEN e.doc_id::bigint END
WHERE s.deleted = false
ON CONFLICT DO NOTHING;

UPDATE public.documents d
SET orphaned_at = NULL
WHERE d.orphaned_at IS NOT NULL
  AND EXISTS (
    SELECT 1 FROM public.media_references r
    WHERE r.media_kind = 'document' AND r.media_id = d.id
  );
