-- Restore media_holder_exists as of 20261228100000_sticker_packs (without the
-- moderation report hold check) before its helper goes away.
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

DROP FUNCTION IF EXISTS public.media_report_hold_exists(text, bigint);
DROP INDEX IF EXISTS public.moderation_media_holds_active_media_idx;
