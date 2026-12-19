DROP TABLE IF EXISTS public.chat_join_request_queries;
DROP TABLE IF EXISTS public.channel_guard_bots;
ALTER TABLE public.bots DROP COLUMN IF EXISTS join_request_queries;
