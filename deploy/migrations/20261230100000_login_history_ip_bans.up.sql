-- Login history, profile/name history and manual IP bans
-- (docs/login-history-and-ip-bans.md).
--
-- These tables keep the trace a moderator needs once sessions are revoked
-- (login history), the names an account or channel used before (profile
-- history) and the IP/subnet bans an admin set by hand, with an expiry
-- (ip_bans). Nothing here drives an automatic action.
--
-- Personal data: IPs and device names. Rows of ordinary accounts are deleted
-- after TELESRV_LOGIN_HISTORY_RETENTION (default 90 days); rows of frozen
-- accounts are kept while the freeze row says frozen. Only the admin panel and
-- the admin API read these tables.

-- Helper for the backfill below: the /24 (IPv4) or /48 (IPv6) network of an
-- address as text, '' for anything that is not an IP. Live rows get the same
-- value computed in Go (internal/app/evasion.SubnetOf).
CREATE OR REPLACE FUNCTION public.login_history_subnet(addr text) RETURNS text
LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE
    a inet;
BEGIN
    IF addr IS NULL OR addr = '' THEN
        RETURN '';
    END IF;
    a := addr::inet;
    IF family(a) = 4 THEN
        RETURN network(set_masklen(a, 24))::text;
    END IF;
    RETURN network(set_masklen(a, 48))::text;
EXCEPTION WHEN others THEN
    RETURN '';
END;
$$;

CREATE TABLE IF NOT EXISTS public.login_history (
    id             bigserial PRIMARY KEY,
    user_id        bigint NOT NULL,
    auth_key_id    bigint NOT NULL DEFAULT 0,
    ip             character varying(64) NOT NULL DEFAULT '',
    subnet         character varying(64) NOT NULL DEFAULT '',
    -- signup | login | ip_change | backfill: what created the row.
    event          character varying(16) NOT NULL,
    device_model   character varying(128) NOT NULL DEFAULT '',
    platform       character varying(64) NOT NULL DEFAULT '',
    system_version character varying(64) NOT NULL DEFAULT '',
    app_version    character varying(64) NOT NULL DEFAULT '',
    api_id         integer NOT NULL DEFAULT 0,
    layer          integer NOT NULL DEFAULT 0,
    lang_code      character varying(16) NOT NULL DEFAULT '',
    first_seen_at  timestamp with time zone NOT NULL DEFAULT now(),
    last_seen_at   timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT login_history_event_check CHECK (event IN ('signup', 'login', 'ip_change', 'backfill'))
);

-- One row per (account, session key, address); a later sighting only moves
-- last_seen_at.
CREATE UNIQUE INDEX IF NOT EXISTS login_history_session_ip_idx
    ON public.login_history (user_id, auth_key_id, ip);
CREATE INDEX IF NOT EXISTS login_history_ip_idx
    ON public.login_history (ip) WHERE ip <> '';
CREATE INDEX IF NOT EXISTS login_history_subnet_idx
    ON public.login_history (subnet) WHERE subnet <> '';
CREATE INDEX IF NOT EXISTS login_history_device_idx
    ON public.login_history (device_model, system_version) WHERE device_model <> '';
CREATE INDEX IF NOT EXISTS login_history_auth_key_idx
    ON public.login_history (auth_key_id) WHERE auth_key_id <> 0;
CREATE INDEX IF NOT EXISTS login_history_last_seen_idx
    ON public.login_history (last_seen_at);

-- Seed the history with the sessions that exist right now, so accounts that
-- are already logged in have a trace from day one.
INSERT INTO public.login_history (
    user_id, auth_key_id, ip, subnet, event, device_model, platform,
    system_version, app_version, api_id, layer, first_seen_at, last_seen_at
)
SELECT a.user_id, a.auth_key_id, a.ip, public.login_history_subnet(a.ip), 'backfill',
       a.device_model, a.platform, a.system_version, a.app_version, a.api_id,
       a.layer, a.created_at, GREATEST(a.active_at, a.created_at)
FROM public.authorizations a
WHERE a.user_id > 0
ON CONFLICT (user_id, auth_key_id, ip) DO NOTHING;

-- Names and usernames an account or channel had. Written by triggers, so every
-- path that renames (client, Bot API, admin panel, SQL) is covered.
CREATE TABLE IF NOT EXISTS public.profile_history (
    id          bigserial PRIMARY KEY,
    peer_type   character varying(8) NOT NULL,
    peer_id     bigint NOT NULL,
    field       character varying(16) NOT NULL,
    old_value   text NOT NULL DEFAULT '',
    new_value   text NOT NULL DEFAULT '',
    changed_at  timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT profile_history_peer_type_check CHECK (peer_type IN ('user', 'channel')),
    CONSTRAINT profile_history_field_check CHECK (field IN ('first_name', 'last_name', 'username', 'title'))
);

CREATE INDEX IF NOT EXISTS profile_history_peer_idx
    ON public.profile_history (peer_type, peer_id, changed_at DESC);
CREATE INDEX IF NOT EXISTS profile_history_username_idx
    ON public.profile_history (lower(new_value)) WHERE field = 'username' AND new_value <> '';
CREATE INDEX IF NOT EXISTS profile_history_changed_idx
    ON public.profile_history (changed_at);

CREATE OR REPLACE FUNCTION public.profile_history_users() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        SELECT 'user', NEW.id, f.field, '', f.val
        FROM (VALUES ('first_name', NEW.first_name::text),
                     ('last_name', NEW.last_name::text),
                     ('username', NEW.username::text)) AS f(field, val)
        WHERE f.val <> '';
        RETURN NULL;
    END IF;
    IF NEW.first_name IS DISTINCT FROM OLD.first_name THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        VALUES ('user', NEW.id, 'first_name', COALESCE(OLD.first_name, ''), COALESCE(NEW.first_name, ''));
    END IF;
    IF NEW.last_name IS DISTINCT FROM OLD.last_name THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        VALUES ('user', NEW.id, 'last_name', COALESCE(OLD.last_name, ''), COALESCE(NEW.last_name, ''));
    END IF;
    IF NEW.username IS DISTINCT FROM OLD.username THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        VALUES ('user', NEW.id, 'username', COALESCE(OLD.username, ''), COALESCE(NEW.username, ''));
    END IF;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION public.profile_history_channels() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        SELECT 'channel', NEW.id, f.field, '', f.val
        FROM (VALUES ('title', NEW.title::text),
                     ('username', COALESCE(NEW.username, '')::text)) AS f(field, val)
        WHERE f.val <> '';
        RETURN NULL;
    END IF;
    IF NEW.title IS DISTINCT FROM OLD.title THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        VALUES ('channel', NEW.id, 'title', COALESCE(OLD.title, ''), COALESCE(NEW.title, ''));
    END IF;
    IF COALESCE(NEW.username, '') IS DISTINCT FROM COALESCE(OLD.username, '') THEN
        INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value)
        VALUES ('channel', NEW.id, 'username', COALESCE(OLD.username, ''), COALESCE(NEW.username, ''));
    END IF;
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS profile_history_users_trg ON public.users;
CREATE TRIGGER profile_history_users_trg
    AFTER INSERT OR UPDATE OF first_name, last_name, username ON public.users
    FOR EACH ROW EXECUTE FUNCTION public.profile_history_users();

DROP TRIGGER IF EXISTS profile_history_channels_trg ON public.channels;
CREATE TRIGGER profile_history_channels_trg
    AFTER INSERT OR UPDATE OF title, username ON public.channels
    FOR EACH ROW EXECUTE FUNCTION public.profile_history_channels();

-- Starting point: the names everyone has now (old_value '' = "as of the
-- migration", not a real change).
INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value, changed_at)
SELECT 'user', u.id, f.field, '', f.val, u.created_at
FROM public.users u
CROSS JOIN LATERAL (VALUES ('first_name', u.first_name::text),
                           ('last_name', u.last_name::text),
                           ('username', u.username::text)) AS f(field, val)
WHERE f.val <> '';

INSERT INTO public.profile_history (peer_type, peer_id, field, old_value, new_value, changed_at)
SELECT 'channel', c.id, f.field, '', f.val, c.created_at
FROM public.channels c
CROSS JOIN LATERAL (VALUES ('title', c.title::text),
                           ('username', COALESCE(c.username, '')::text)) AS f(field, val)
WHERE f.val <> '';

-- Manual IP / subnet bans from the admin panel. They refuse new sign-ups and
-- log-ins from the network until expires_at; existing sessions keep working.
CREATE TABLE IF NOT EXISTS public.ip_bans (
    id          bigserial PRIMARY KEY,
    network     cidr NOT NULL,
    reason      text NOT NULL,
    actor       text NOT NULL,
    created_at  timestamp with time zone NOT NULL DEFAULT now(),
    expires_at  timestamp with time zone NOT NULL,
    lifted_by   text NOT NULL DEFAULT '',
    lifted_at   timestamp with time zone,
    CONSTRAINT ip_bans_expiry_check CHECK (expires_at > created_at)
);

CREATE INDEX IF NOT EXISTS ip_bans_active_idx
    ON public.ip_bans (expires_at) WHERE lifted_at IS NULL;
