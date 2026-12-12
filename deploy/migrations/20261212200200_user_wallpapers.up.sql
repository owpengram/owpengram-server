-- Wallpapers uploaded with account.uploadWallPaper
-- (internal/store/postgres/user_wallpaper.go).
--
-- user_wallpapers: one row per upload. Anyone holding (id, access_hash) or
-- the slug may use it, as on Telegram. document is a snapshot of the stored
-- JPEG document (immutable). settings are the wallPaperSettings of the
-- upload. for_chat marks uploads for messages.setChatWallPaper, which are not
-- added to the owner's list. A retried upload of the same file returns the
-- existing row (unique owner_user_id + document_id).
CREATE TABLE IF NOT EXISTS public.user_wallpapers (
    id bigint PRIMARY KEY,
    access_hash bigint NOT NULL,
    slug text NOT NULL,
    owner_user_id bigint NOT NULL,
    document_id bigint NOT NULL,
    document jsonb NOT NULL,
    settings jsonb,
    for_chat boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS user_wallpapers_slug_key ON public.user_wallpapers (slug);
CREATE UNIQUE INDEX IF NOT EXISTS user_wallpapers_owner_document_key ON public.user_wallpapers (owner_user_id, document_id);

-- user_wallpaper_saves: each user's saved/installed user-uploaded wallpapers,
-- the non-catalog part of account.getWallPapers (newest first), with the
-- settings they were saved with.
CREATE TABLE IF NOT EXISTS public.user_wallpaper_saves (
    user_id bigint NOT NULL,
    wallpaper_id bigint NOT NULL REFERENCES public.user_wallpapers (id) ON DELETE CASCADE,
    settings jsonb,
    saved_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    PRIMARY KEY (user_id, wallpaper_id)
);

CREATE INDEX IF NOT EXISTS user_wallpaper_saves_user_saved_idx ON public.user_wallpaper_saves (user_id, saved_at DESC);
