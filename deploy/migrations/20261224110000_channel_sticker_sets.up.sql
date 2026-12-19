-- Bot API wave 4 (misc): the sticker set of a supergroup.
--
-- channel_sticker_sets: one row per supergroup that has a group sticker set
--   (channels.setStickers / Bot API setChatStickerSet). Removing the set
--   deletes the row. The set itself is referenced by id; a deleted set simply
--   stops being shown.

CREATE TABLE public.channel_sticker_sets (
    channel_id bigint PRIMARY KEY REFERENCES public.channels(id) ON DELETE CASCADE,
    sticker_set_id bigint NOT NULL,
    updated_at integer NOT NULL,
    CONSTRAINT channel_sticker_sets_shape_check CHECK (sticker_set_id <> 0 AND updated_at > 0)
);
