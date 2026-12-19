DELETE FROM public.bot_api_updates
    WHERE update_kind IN ('business_connection', 'business_message', 'edited_business_message', 'deleted_business_messages');

DO $$
DECLARE
    kind_def text;
    shape_def text;
    added text := '''business_connection''::character varying, ''business_message''::character varying, '
        || '''edited_business_message''::character varying, ''deleted_business_messages''::character varying, ';
BEGIN
    SELECT pg_get_constraintdef(oid) INTO kind_def FROM pg_constraint
        WHERE conname = 'bot_api_updates_kind_check' AND conrelid = 'public.bot_api_updates'::regclass;
    SELECT pg_get_constraintdef(oid) INTO shape_def FROM pg_constraint
        WHERE conname = 'bot_api_updates_callback_shape_check' AND conrelid = 'public.bot_api_updates'::regclass;
    IF kind_def IS NULL OR shape_def IS NULL OR position('business_connection' IN kind_def) = 0
        OR position('event_payload' IN kind_def) > 0 THEN
        RETURN;
    END IF;
    EXECUTE 'ALTER TABLE public.bot_api_updates DROP CONSTRAINT bot_api_updates_kind_check, '
        || 'DROP CONSTRAINT bot_api_updates_callback_shape_check';
    EXECUTE 'ALTER TABLE public.bot_api_updates ADD CONSTRAINT bot_api_updates_kind_check ' || replace(kind_def, added, '')
        || ', ADD CONSTRAINT bot_api_updates_callback_shape_check ' || replace(shape_def, added, '');
END
$$;

DROP TABLE IF EXISTS public.business_bot_stories;
DROP TABLE IF EXISTS public.business_bot_messages;
DROP TABLE IF EXISTS public.business_bot_connections;
