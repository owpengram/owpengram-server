DROP TRIGGER IF EXISTS profile_history_users_trg ON public.users;
DROP TRIGGER IF EXISTS profile_history_channels_trg ON public.channels;
DROP FUNCTION IF EXISTS public.profile_history_users();
DROP FUNCTION IF EXISTS public.profile_history_channels();
DROP TABLE IF EXISTS public.ip_bans;
DROP TABLE IF EXISTS public.profile_history;
DROP TABLE IF EXISTS public.login_history;
DROP FUNCTION IF EXISTS public.login_history_subnet(text);
