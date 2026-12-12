-- Story stealth mode (stories.activateStealthMode, Premium): per-user timers.
--
-- active_until: the user's story views are not recorded until this Unix time
-- (stories_stealth_future_period after activation).
-- cooldown_until: a new activation is refused until this Unix time
-- (stories_stealth_cooldown_period after activation).
-- Views recorded in the stories_stealth_past_period before activation are
-- deleted from story_views when the mode is activated.
CREATE TABLE IF NOT EXISTS public.story_stealth_modes (
    user_id bigint PRIMARY KEY,
    active_until integer DEFAULT 0 NOT NULL,
    cooldown_until integer DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT story_stealth_modes_user_check CHECK (user_id > 0)
);
