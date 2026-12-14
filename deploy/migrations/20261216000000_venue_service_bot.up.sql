-- Built-in @geo: the venue (places) search bot. Clients' location pickers call
-- messages.getInlineBotResults on the bot named in help.getConfig's
-- venue_search_username / app config stories_venue_search_username with a
-- geo_point; this one answers synchronously in-process (rpc.ServiceBotInlineResults)
-- with OpenStreetMap venues, the role Telegram's own @foursquare plays.
--
-- access_hash is double-written with domain.VenueBotAccessHash; the two must
-- never drift, exactly as for the other service bots.
--
-- inline_placeholder must be non-empty (else BOT_INLINE_DISABLED) and
-- bot_inline_geo must be true: clients only attach their location to the
-- inline query when the bot user carries bot_inline_geo, and the edge refuses
-- a geo_point for a bot without it (BOT_INLINE_GEO_NOT_ALLOWED).
--
-- The handle is 3 characters, below every self-service floor (5 editable, 4
-- collectible), so no ordinary account can hold it. An operator could still
-- have assigned it by hand from the admin panel; release it from any other
-- holder first so the unique index on lower(users.username) can never fail
-- this migration.

DELETE FROM public.peer_usernames
WHERE username_lower = 'geo'
  AND NOT (peer_type = 'user' AND peer_id = 1250000019);

UPDATE public.users SET username = '', updated_at = now()
WHERE lower(username) = 'geo' AND id <> 1250000019;

UPDATE public.channels SET username = ''
WHERE lower(COALESCE(username, '')) = 'geo';

INSERT INTO public.users (
    id, access_hash, phone, first_name, last_name, username, country_code,
    created_at, updated_at, verified, support, about, last_seen_at,
    default_history_ttl_period, is_bot, bot_info_version, premium_expires_at,
    emoji_status_document_id, emoji_status_until, color_set, color,
    color_background_emoji_id, profile_color_set, profile_color,
    profile_color_background_emoji_id
) VALUES (
    1250000019, 2482945445463973718, '', 'Places', '', 'geo', '',
    now(), now(), true, false,
    'Finds places near you for the location picker. Data © OpenStreetMap contributors.',
    0, 0, true, 1, NULL, 0, 0, false, 0, 0, false, 0, 0
)
ON CONFLICT (id) DO UPDATE SET
    access_hash = EXCLUDED.access_hash,
    phone = EXCLUDED.phone,
    first_name = EXCLUDED.first_name,
    last_name = EXCLUDED.last_name,
    username = EXCLUDED.username,
    verified = EXCLUDED.verified,
    support = EXCLUDED.support,
    about = EXCLUDED.about,
    is_bot = EXCLUDED.is_bot,
    bot_info_version = GREATEST(public.users.bot_info_version, EXCLUDED.bot_info_version),
    updated_at = now();

INSERT INTO public.bots (
    bot_user_id, owner_user_id, token_secret, description, commands,
    bot_chat_history, bot_nochats, inline_placeholder, created_at, updated_at,
    menu_button_type, menu_button_text, menu_button_url, bot_inline_geo
) VALUES (
    1250000019, 1250000019, '',
    'Find places nearby. Data © OpenStreetMap contributors.',
    '[]'::jsonb,
    false, true, 'Search places', now(), now(), 0, '', '', true
)
ON CONFLICT (bot_user_id) DO UPDATE SET
    owner_user_id = EXCLUDED.owner_user_id,
    token_secret = EXCLUDED.token_secret,
    description = EXCLUDED.description,
    commands = EXCLUDED.commands,
    bot_chat_history = EXCLUDED.bot_chat_history,
    bot_nochats = EXCLUDED.bot_nochats,
    inline_placeholder = EXCLUDED.inline_placeholder,
    menu_button_type = EXCLUDED.menu_button_type,
    menu_button_text = EXCLUDED.menu_button_text,
    menu_button_url = EXCLUDED.menu_button_url,
    bot_inline_geo = EXCLUDED.bot_inline_geo,
    updated_at = now();

INSERT INTO public.peer_usernames (
    username_lower, username, peer_type, peer_id, active, editable, sort_order, updated_at
)
VALUES ('geo', 'geo', 'user', 1250000019, true, true, 0, now())
ON CONFLICT (username_lower) DO UPDATE SET
    username = EXCLUDED.username,
    peer_type = EXCLUDED.peer_type,
    peer_id = EXCLUDED.peer_id,
    active = EXCLUDED.active,
    editable = EXCLUDED.editable,
    updated_at = now();

INSERT INTO public.read_model_versions (model, owner_user_id, peer_type, peer_id, version, updated_at, hash)
VALUES
    ('contact_account', 1250000019, 'user', 1250000019, 1, now(), 12500000190001),
    ('channel_active_memberships', 1250000019, 'user', 1250000019, 1, now(), 12500000190002)
ON CONFLICT (model, owner_user_id, peer_type, peer_id) DO UPDATE SET
    version = GREATEST(public.read_model_versions.version, EXCLUDED.version),
    updated_at = now(),
    hash = EXCLUDED.hash;
