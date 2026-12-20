-- Storage retention deleted media that was still in use (prod, 2026-12-20).
--
-- media_references only knew messages, profile photos, sticker sets and
-- gifts. A channel's current photo (channels.photo_id) was not a reference:
-- once the last message embedding it (a link preview of the channel) was
-- deleted, the photo was marked orphaned and the hourly sweep deleted it, so
-- the channel lost its avatar. The same could happen to anything else that
-- holds a document/photo id in its own column.
--
-- 1. media_holder_exists(kind, id): every place outside messages that holds a
--    document/photo id. Orphan marking, the sweep's candidate lists and the
--    final check before a delete all consult it, so a held item is never
--    orphaned or deleted, whether or not a write path registered a
--    reference. Add a holder here when a new column starts holding media.
-- 2. Backfill references for live messages from their stored media (link
--    previews, service-action photos, games, paid media... were not
--    registered) and for current channel/community photos.
-- 3. Clear orphaned_at on everything that is referenced or held now.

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
  ELSE false
END
$fn$;

-- Live private-chat message boxes: every photo/document in the stored media.
INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'photo', p.id, 'message_box', 'user:' || b.owner_user_id || ':box:' || b.box_id
FROM public.message_boxes b
CROSS JOIN LATERAL jsonb_path_query(b.media, 'lax $.**.photo.id') AS j(v)
JOIN public.photos p ON p.id = (j.v #>> '{}')::numeric
WHERE NOT b.deleted AND b.media IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'document', d.id, 'message_box', 'user:' || b.owner_user_id || ':box:' || b.box_id
FROM public.message_boxes b
CROSS JOIN LATERAL jsonb_path_query(b.media, 'lax $.**.document.id') AS j(v)
JOIN public.documents d ON d.id = (j.v #>> '{}')::numeric
WHERE NOT b.deleted AND b.media IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'document', d.id, 'message_box', 'user:' || b.owner_user_id || ':box:' || b.box_id
FROM public.message_boxes b
CROSS JOIN LATERAL jsonb_path_query(b.media, 'lax $.**.live_photo_video.id') AS j(v)
JOIN public.documents d ON d.id = (j.v #>> '{}')::numeric
WHERE NOT b.deleted AND b.media IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

-- Live channel messages: media, plus the photo/wallpaper of service actions
-- ("channel photo changed" keeps showing the photo it set).
INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'photo', p.id, 'channel_message', 'channel:' || m.channel_id || ':msg:' || m.id
FROM public.channel_messages m
CROSS JOIN LATERAL jsonb_path_query(m.media, 'lax $.**.photo.id') AS j(v)
JOIN public.photos p ON p.id = (j.v #>> '{}')::numeric
WHERE NOT m.deleted AND m.media IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'document', d.id, 'channel_message', 'channel:' || m.channel_id || ':msg:' || m.id
FROM public.channel_messages m
CROSS JOIN LATERAL jsonb_path_query(m.media, 'lax $.**.document.id') AS j(v)
JOIN public.documents d ON d.id = (j.v #>> '{}')::numeric
WHERE NOT m.deleted AND m.media IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'document', d.id, 'channel_message', 'channel:' || m.channel_id || ':msg:' || m.id
FROM public.channel_messages m
CROSS JOIN LATERAL jsonb_path_query(m.media, 'lax $.**.live_photo_video.id') AS j(v)
JOIN public.documents d ON d.id = (j.v #>> '{}')::numeric
WHERE NOT m.deleted AND m.media IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'photo', p.id, 'channel_message', 'channel:' || m.channel_id || ':msg:' || m.id
FROM public.channel_messages m
CROSS JOIN LATERAL jsonb_path_query(m.action, 'lax $.Photo.id') AS j(v)
JOIN public.photos p ON p.id = (j.v #>> '{}')::numeric
WHERE NOT m.deleted AND m.action IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT DISTINCT 'document', d.id, 'channel_message', 'channel:' || m.channel_id || ':msg:' || m.id
FROM public.channel_messages m
CROSS JOIN LATERAL jsonb_path_query(m.action, 'lax $.Wallpaper.document.id') AS j(v)
JOIN public.documents d ON d.id = (j.v #>> '{}')::numeric
WHERE NOT m.deleted AND m.action IS NOT NULL AND jsonb_typeof(j.v) = 'number'
ON CONFLICT DO NOTHING;

-- Current channel and community photos (ref kinds channel_photo and
-- community_photo, maintained by the photo write paths from now on).
INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT 'photo', c.photo_id, 'channel_photo', 'channel:' || c.id
FROM public.channels c
JOIN public.photos p ON p.id = c.photo_id
WHERE c.photo_id <> 0
ON CONFLICT DO NOTHING;

INSERT INTO public.media_references (media_kind, media_id, ref_kind, ref_key)
SELECT 'photo', c.photo_id, 'community_photo', 'community:' || c.id
FROM public.communities c
JOIN public.photos p ON p.id = c.photo_id
WHERE c.photo_id <> 0
ON CONFLICT DO NOTHING;

-- Nothing referenced or held stays marked orphaned.
UPDATE public.documents d SET orphaned_at = NULL
WHERE d.orphaned_at IS NOT NULL
  AND (EXISTS (SELECT 1 FROM public.media_references r WHERE r.media_kind = 'document' AND r.media_id = d.id)
       OR public.media_holder_exists('document', d.id));

UPDATE public.photos p SET orphaned_at = NULL
WHERE p.orphaned_at IS NOT NULL
  AND (EXISTS (SELECT 1 FROM public.media_references r WHERE r.media_kind = 'photo' AND r.media_id = p.id)
       OR public.media_holder_exists('photo', p.id));
