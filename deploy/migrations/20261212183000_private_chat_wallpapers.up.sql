-- Per-chat wallpapers of private chats (messages.setChatWallPaper on a user
-- peer, internal/store/postgres/private_chat_wallpaper.go).
--
-- One row per (owner, peer user): the owner's side of the chat. wallpaper is
-- what userFull.wallpaper returns to the owner; overridden marks a wallpaper
-- the peer forced with for_both (userFull.wallpaper_overridden) and
-- previous_wallpaper is the owner's own wallpaper from before that override,
-- restored by a revert. Rows whose state is empty are deleted.
CREATE TABLE IF NOT EXISTS public.private_chat_wallpapers (
    user_id bigint NOT NULL,
    peer_user_id bigint NOT NULL,
    wallpaper jsonb,
    overridden boolean DEFAULT false NOT NULL,
    previous_wallpaper jsonb,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (user_id, peer_user_id)
);

CREATE INDEX IF NOT EXISTS private_chat_wallpapers_peer_idx ON public.private_chat_wallpapers (peer_user_id);
