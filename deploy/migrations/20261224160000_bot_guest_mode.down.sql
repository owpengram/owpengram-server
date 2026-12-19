DELETE FROM public.bot_api_updates WHERE update_kind = 'guest_message';

DROP TABLE IF EXISTS public.bot_guest_queries;

ALTER TABLE public.bots DROP COLUMN IF EXISTS guest_chat;
