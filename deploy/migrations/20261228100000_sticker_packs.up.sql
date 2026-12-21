-- Sticker and custom emoji packs: built-in sticker sets, custom emoji sets and
-- the Telegram system sets (animated emoji, dice, status pack, ...) now come
-- from versioned packs (internal/app/stickerpack, docs/sticker-packs.md), the
-- way the GIF catalog comes from GIF packs, instead of the data/sticker-seed
-- folder that was re-scanned at every start.
--
-- sticker_packs records which version of each pack this server imported, so a
-- restart skips an unchanged pack and a newer version upgrades its sets in
-- place (set ids and document ids are kept).
CREATE TABLE IF NOT EXISTS public.sticker_packs (
    pack_id         text PRIMARY KEY,
    kind            text NOT NULL DEFAULT '',
    name            text NOT NULL,
    author          text NOT NULL DEFAULT '',
    description     text NOT NULL DEFAULT '',
    version         integer NOT NULL,
    manifest_sha256 text NOT NULL DEFAULT '',
    set_count       integer NOT NULL DEFAULT 0,
    item_count      integer NOT NULL DEFAULT 0,
    source          text NOT NULL DEFAULT '',
    -- The system pack's message effects (messages.getAvailableEffects),
    -- loaded into memory at every start; empty for other packs.
    effects         jsonb NOT NULL DEFAULT '[]'::jsonb,
    imported_at     timestamp with time zone NOT NULL DEFAULT now()
);

-- A set that came from a pack carries the pack id; sets made by users, bots,
-- the admin panel or the old seed keep it empty. The pack owns such a set's
-- title, stickers and order: the old seed import leaves it alone and the admin
-- panel refuses to edit those fields.
ALTER TABLE public.sticker_sets ADD COLUMN IF NOT EXISTS pack_id text DEFAULT ''::text NOT NULL;
-- A pack set with "featured": false stays out of Trending (an admin can still
-- archive any set on top of that).
ALTER TABLE public.sticker_sets ADD COLUMN IF NOT EXISTS featured_hidden boolean DEFAULT false NOT NULL;

CREATE INDEX IF NOT EXISTS sticker_sets_pack_id_idx
    ON public.sticker_sets (pack_id)
    WHERE pack_id <> '';

-- The system pack's message effects hold documents (the effect stickers and
-- animations, most of them in no sticker set): media_holder_exists must see
-- them, or the storage retention sweep could delete an effect's files.
-- Same function as in 20261225100000_media_holders plus the sticker_packs
-- clause at the end of the document branch.
CREATE OR REPLACE FUNCTION public.media_holder_exists(p_kind text, p_id bigint)
RETURNS boolean
LANGUAGE sql STABLE
AS $fn$
SELECT CASE
  WHEN p_id IS NULL OR p_id = 0 THEN false
  WHEN p_kind = 'photo' THEN
       EXISTS (SELECT 1 FROM public.channels WHERE photo_id = p_id)
    OR EXISTS (SELECT 1 FROM public.communities WHERE photo_id = p_id)
    OR EXISTS (SELECT 1 FROM public.contacts WHERE personal_photo_id = p_id AND personal_photo_id <> 0)
    OR EXISTS (SELECT 1 FROM public.profile_photos WHERE photo_id = p_id AND active)
    OR EXISTS (SELECT 1 FROM public.bot_apps WHERE photo_id = p_id)
    OR EXISTS (SELECT 1 FROM public.bot_app_preview_media WHERE photo_id = p_id)
    OR EXISTS (SELECT 1 FROM public.bot_games
               WHERE jsonb_path_exists(photo, 'lax $.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.stories
               WHERE jsonb_path_exists(media, 'lax $.**.photo.id ? (@ == $id)', jsonb_build_object('id', p_id)))
  WHEN p_kind = 'document' THEN
       EXISTS (SELECT 1 FROM public.sticker_sets
               WHERE NOT deleted
                 AND (document_ids @> to_jsonb(p_id) OR document_ids @> to_jsonb(p_id::text)
                      OR thumb_document_id = p_id OR thumb_file_document_id = p_id))
    OR EXISTS (SELECT 1 FROM public.user_sticker_collections WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.gif_catalog WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.saved_music WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.themes WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.user_wallpapers
               WHERE document_id = p_id
                  OR jsonb_path_exists(document, 'lax $.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.gallery_wallpapers
               WHERE jsonb_path_exists(document, 'lax $.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.private_chat_wallpapers
               WHERE jsonb_path_exists(wallpaper, 'lax $.document.id ? (@ == $id)', jsonb_build_object('id', p_id))
                  OR jsonb_path_exists(previous_wallpaper, 'lax $.document.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.users
               WHERE emoji_status_document_id = p_id
                  OR color_background_emoji_id = p_id
                  OR profile_color_background_emoji_id = p_id
                  OR jsonb_path_exists(emoji_status_collectible, 'lax $.* ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.channels
               WHERE emoji_status_document_id = p_id
                  OR color_background_emoji_id = p_id
                  OR profile_color_background_emoji_id = p_id
                  OR jsonb_path_exists(wallpaper, 'lax $.document.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.channel_forum_topics WHERE icon_emoji_id = p_id)
    OR EXISTS (SELECT 1 FROM public.available_reactions
               WHERE p_id IN (static_icon_id, center_icon_id, select_animation_id, activate_animation_id,
                              effect_animation_id, around_animation_id, appear_animation_id))
    OR EXISTS (SELECT 1 FROM public.verification_icons WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.custom_verifications WHERE icon_document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.bot_verifier_settings WHERE icon_document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.star_gift_catalog_revisions WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.star_gift_collectible_models
               WHERE document_id = p_id OR official_document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.star_gift_collectible_patterns
               WHERE document_id = p_id OR official_document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.ai_compose_tones WHERE emoji_id = p_id)
    OR EXISTS (SELECT 1 FROM public.bot_apps WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.bot_app_preview_media WHERE document_id = p_id)
    OR EXISTS (SELECT 1 FROM public.bot_games
               WHERE jsonb_path_exists(document, 'lax $.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.attach_menu_bots
               WHERE jsonb_path_exists(icons, 'lax $[*].DocumentID ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.user_business_profiles
               WHERE jsonb_path_exists(intro, 'lax $.StickerDocumentID ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.stories
               WHERE jsonb_path_exists(media, 'lax $.**.document.id ? (@ == $id)', jsonb_build_object('id', p_id))
                  OR jsonb_path_exists(media, 'lax $.**.live_photo_video.id ? (@ == $id)', jsonb_build_object('id', p_id)))
    OR EXISTS (SELECT 1 FROM public.sticker_packs
               WHERE jsonb_path_exists(effects, 'lax $[*] ? (@.static_icon_id == $id || @.effect_sticker_id == $id || @.effect_animation_id == $id)',
                                       jsonb_build_object('id', p_id)))
  ELSE false
END
$fn$;
