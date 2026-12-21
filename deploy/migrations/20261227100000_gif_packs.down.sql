DROP INDEX IF EXISTS public.gif_catalog_pack_item_uniq;
ALTER TABLE public.gif_catalog DROP COLUMN IF EXISTS pack_item_id;
ALTER TABLE public.gif_catalog DROP COLUMN IF EXISTS pack_id;
DROP TABLE IF EXISTS public.gif_packs;
