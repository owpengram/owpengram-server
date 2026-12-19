ALTER TABLE public.bot_api_updates DROP COLUMN IF EXISTS callback_game_short_name;
DROP TABLE IF EXISTS public.bot_game_scores;
DROP TABLE IF EXISTS public.bot_games;
