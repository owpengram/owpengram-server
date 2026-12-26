-- Media kept as evidence by a moderation report is never deleted by storage
-- cleanup while the hold is active.
--
-- A report stores one moderation_media_holds row per file of the reported
-- media (internal/app/moderation/evidence.go): storage_key is the file's
-- location key, "photo:<photo id>:<size>" for a photo, "doc:<document id>" and
-- "doc:<document id>:<thumb>" for a document. Before this migration no cleanup
-- path looked at that table: once the reported message was deleted, its media
-- became an orphan and the orphan sweep (or "hard" retention, eviction, a
-- manual purge) could delete the very files the report points to.
--
-- 1. media_report_hold_exists(kind, id): an active (released_at IS NULL) hold
--    on any file of that photo/document. Used directly by "hard" retention,
--    the manual purge and eviction, which by design ignore every other
--    reference, but not evidence.
-- 2. media_holder_exists gains the same check, so the orphan sweep never marks,
--    lists or deletes held media (the delete re-checks under a row lock).
--
-- Holds are not released today (nothing sets released_at): evidence is kept
-- for as long as the report exists. A future release must re-run the
-- OrphanDocumentIfUnreferenced/OrphanPhotoIfUnreferenced check for the
-- released media, or the orphan sweep never sees it again.

CREATE INDEX IF NOT EXISTS moderation_media_holds_active_media_idx
    ON public.moderation_media_holds (media_kind, split_part(storage_key, ':', 2))
    WHERE released_at IS NULL;

CREATE OR REPLACE FUNCTION public.media_report_hold_exists(p_kind text, p_id bigint)
RETURNS boolean
LANGUAGE sql STABLE
AS $fn$
SELECT p_id IS NOT NULL AND p_id > 0 AND p_kind IN ('photo', 'document') AND EXISTS (
  SELECT 1 FROM public.moderation_media_holds h
  WHERE h.released_at IS NULL
    AND h.media_kind = p_kind
    AND split_part(h.storage_key, ':', 2) = p_id::text
    AND split_part(h.storage_key, ':', 1) = CASE p_kind WHEN 'photo' THEN 'photo' ELSE 'doc' END
)
$fn$;

-- Same function as in 20261228100000_sticker_packs plus the report-hold check
-- at the start of both branches.
CREATE OR REPLACE FUNCTION public.media_holder_exists(p_kind text, p_id bigint)
RETURNS boolean
LANGUAGE sql STABLE
AS $fn$
SELECT CASE
  WHEN p_id IS NULL OR p_id = 0 THEN false
  WHEN p_kind = 'photo' THEN
       public.media_report_hold_exists('photo', p_id)
    OR EXISTS (SELECT 1 FROM public.channels WHERE photo_id = p_id)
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
       public.media_report_hold_exists('document', p_id)
    OR EXISTS (SELECT 1 FROM public.sticker_sets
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
