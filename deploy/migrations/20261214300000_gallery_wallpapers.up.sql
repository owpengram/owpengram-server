-- The server's wallpaper gallery (account.getWallPapers), edited by the
-- operator in the admin panel (internal/app/wallpapers/gallery.go,
-- internal/store/postgres/gallery_wallpaper.go).
--
-- gallery_wallpaper_state.customized is false until the operator first edits
-- the gallery. While it is false the gallery IS the embedded default catalog
-- (internal/seed/appearance) as compiled into the running binary: its ids,
-- slugs, access hashes and order, whatever set the binary ships, with a list
-- hash derived from that set (tdesktop.DefaultWallPapersHash), so replacing
-- the set makes clients refetch. The first edit lays the current defaults out as rows
-- (position = catalog order) and switches it on; "Reset to defaults" switches
-- it off again and soft-deletes the operator's own wallpapers.
--
-- kind:
--   seed  - an entry of an embedded catalog. seed is the catalog entry
--           itself (JSON as in default_appearance_seed.json), archived at
--           startup for every catalog the binary embeds (current and legacy)
--           and kept forever, so a wallpaper users installed, or a chat theme
--           slug (aliases), keeps resolving after the embedded default set is
--           replaced. Seed rows that are not in the current default gallery
--           (older sets, chat-theme-only wallpapers) are soft-deleted.
--   image - an operator-uploaded JPEG; document is a snapshot of the stored
--           image document (doc:<id>, doc:<id>:m), like user_wallpapers.
--   fill  - a solid colour or gradient (wallPaperNoFile), no document.
--
-- Nothing is hard-deleted: deleted_at takes a wallpaper out of the list (and
-- the admin page) while users who installed it, and chats that use it, keep
-- resolving it. Slugs are not unique: the catalog reuses one pattern slug
-- with different colours.
CREATE TABLE IF NOT EXISTS public.gallery_wallpapers (
    id bigint PRIMARY KEY,
    access_hash bigint NOT NULL,
    slug text DEFAULT '' NOT NULL,
    kind text NOT NULL,
    seed jsonb,
    document jsonb,
    aliases text[] DEFAULT '{}'::text[] NOT NULL,
    pattern boolean DEFAULT false NOT NULL,
    dark boolean DEFAULT false NOT NULL,
    settings jsonb,
    "position" integer DEFAULT 0 NOT NULL,
    hidden boolean DEFAULT false NOT NULL,
    deleted_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT gallery_wallpapers_kind_check CHECK (kind IN ('seed', 'image', 'fill')),
    CONSTRAINT gallery_wallpapers_seed_check CHECK (kind <> 'seed' OR seed IS NOT NULL),
    CONSTRAINT gallery_wallpapers_image_document_check CHECK (kind <> 'image' OR document IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS gallery_wallpapers_slug_idx ON public.gallery_wallpapers (slug) WHERE slug <> '';

-- One row (id = 1) once the gallery has been edited; no row = not customized.
CREATE TABLE IF NOT EXISTS public.gallery_wallpaper_state (
    id smallint PRIMARY KEY DEFAULT 1,
    customized boolean DEFAULT false NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT gallery_wallpaper_state_singleton CHECK (id = 1)
);
