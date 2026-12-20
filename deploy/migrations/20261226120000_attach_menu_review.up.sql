-- Attachment menu bots: operator review, promotion, real labels (2026-12-20).
--
-- Any bot that set a web app menu button was registered for the attachment
-- menu, labelled with its main app's short name ("main"), and pushed into
-- every user's paperclip menu (clients list every getAttachMenuBots entry
-- with show_in_attach_menu, even inactive ones). @BotFather and @PremiumBot
-- got rows the same way when their built-in mini apps were set up.
--
-- 1. review_status: a registration reaches clients only once an operator
--    approves it (admin panel). promoted: an approved bot is offered to
--    every user; otherwise only users who added it see it.
-- 2. Built-in (system) bots never have an attachment-menu entry: their rows
--    and install states go. The id list mirrors domain.SystemUserIDs (a Go
--    test checks it).
-- 3. Existing third-party rows stay usable for the users who added them:
--    approved (not promoted), shown in the attachment and side menu, and
--    labelled with the bot's name instead of "main".

ALTER TABLE public.attach_menu_bots
    ADD COLUMN review_status TEXT NOT NULL DEFAULT 'pending',
    ADD COLUMN promoted BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN reviewed_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN reviewed_at TIMESTAMPTZ,
    ADD CONSTRAINT attach_menu_bots_review_status_check
        CHECK (review_status IN ('pending', 'approved', 'disabled'));

DELETE FROM public.attach_menu_user_states
WHERE bot_user_id IN (777000, 93372553, 1063110917, 1250000007, 1250000011,
                      1250000013, 1250000015, 1250000017, 1250000019);

DELETE FROM public.attach_menu_bots
WHERE bot_user_id IN (777000, 93372553, 1063110917, 1250000007, 1250000011,
                      1250000013, 1250000015, 1250000017, 1250000019);

UPDATE public.attach_menu_bots a
SET review_status = 'approved',
    reviewed_by = 'migration 20261226120000',
    reviewed_at = now(),
    show_in_attach_menu = TRUE,
    show_in_side_menu = TRUE,
    short_name = LEFT(COALESCE(NULLIF(btrim(u.first_name), ''),
                               NULLIF(btrim(u.username), ''),
                               a.short_name), 64),
    updated_at = now()
FROM public.users u
WHERE u.id = a.bot_user_id;

CREATE INDEX attach_menu_bots_review_idx ON public.attach_menu_bots (review_status, bot_user_id);
