-- Remove the built-in @geo seed. Its private history (if any) is left alone,
-- same as the @gif down migration.
DELETE FROM public.read_model_versions
WHERE owner_user_id = 1250000019 AND peer_type = 'user' AND peer_id = 1250000019;

DELETE FROM public.peer_usernames
WHERE peer_type = 'user' AND peer_id = 1250000019;

DELETE FROM public.bots WHERE bot_user_id = 1250000019;
