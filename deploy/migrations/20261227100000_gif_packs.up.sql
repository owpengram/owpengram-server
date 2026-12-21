-- GIF packs: the GIF catalog's content now comes from versioned packs
-- (pack.json + canonical MP4s, see internal/app/gifpack and docs/gif-packs.md)
-- instead of a folder of loose files with categories guessed from titles.
--
-- gif_packs records which version of each pack this server has imported, so a
-- restart skips an unchanged pack without reading its media and a newer
-- version upgrades the catalog in place.
CREATE TABLE IF NOT EXISTS public.gif_packs (
    pack_id         text PRIMARY KEY,
    name            text NOT NULL,
    author          text NOT NULL DEFAULT '',
    description     text NOT NULL DEFAULT '',
    version         integer NOT NULL,
    manifest_sha256 text NOT NULL DEFAULT '',
    gif_count       integer NOT NULL DEFAULT 0,
    source          text NOT NULL DEFAULT '',
    imported_at     timestamp with time zone NOT NULL DEFAULT now()
);

-- A catalog entry that came from a pack carries the pack id and the GIF's id
-- inside it; panel uploads keep both empty. (pack_id, pack_item_id) is how a
-- re-import or upgrade finds the entry it already made.
ALTER TABLE public.gif_catalog ADD COLUMN IF NOT EXISTS pack_id text DEFAULT ''::text NOT NULL;
ALTER TABLE public.gif_catalog ADD COLUMN IF NOT EXISTS pack_item_id text DEFAULT ''::text NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS gif_catalog_pack_item_uniq
    ON public.gif_catalog (pack_id, pack_item_id)
    WHERE pack_id <> '';
