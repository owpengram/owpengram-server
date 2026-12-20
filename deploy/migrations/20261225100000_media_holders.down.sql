-- The backfilled media_references rows are kept: they only make the storage
-- sweep keep more, never less.
DELETE FROM public.media_references WHERE ref_kind IN ('channel_photo', 'community_photo');
DROP FUNCTION IF EXISTS public.media_holder_exists(text, bigint);
