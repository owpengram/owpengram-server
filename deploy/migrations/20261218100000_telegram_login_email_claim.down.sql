ALTER TABLE public.telegram_login_requests
    DROP CONSTRAINT telegram_login_requests_consent_scope_check,
    DROP CONSTRAINT telegram_login_requests_claims_check,
    DROP CONSTRAINT telegram_login_requests_terminal_shape_check;

-- Approved email-server rows carry phone_shared with an empty phone_number,
-- which the original consent check rejects; drop the consent on them.
UPDATE public.telegram_login_requests SET phone_shared = false WHERE phone_shared AND phone_number = '';

ALTER TABLE public.telegram_login_requests DROP COLUMN email;

ALTER TABLE public.telegram_login_requests
    ADD CONSTRAINT telegram_login_requests_consent_scope_check CHECK (
        (NOT write_allowed OR 'telegram:bot_access' = ANY(requested_scopes))
        AND (NOT phone_shared OR 'phone' = ANY(requested_scopes))
        AND ((phone_shared AND phone_number <> '') OR (NOT phone_shared AND phone_number = ''))
    ),
    ADD CONSTRAINT telegram_login_requests_claims_check CHECK (
        length(profile_name) <= 255 AND length(given_name) <= 255 AND length(family_name) <= 255
        AND length(preferred_username) <= 64 AND length(picture) <= 4096 AND length(phone_number) <= 32
    ),
    ADD CONSTRAINT telegram_login_requests_terminal_shape_check CHECK (
        (status = 'pending' AND authorized_user_id IS NULL AND profile_name = '' AND given_name = ''
            AND family_name = '' AND preferred_username = '' AND picture = '' AND phone_number = ''
            AND NOT write_allowed AND NOT phone_shared AND approved_at IS NULL AND declined_at IS NULL)
        OR (status = 'approved' AND authorized_user_id IS NOT NULL AND approved_at IS NOT NULL AND declined_at IS NULL
            AND (('profile' = ANY(requested_scopes) AND profile_name <> '' AND given_name <> '')
                 OR (NOT ('profile' = ANY(requested_scopes)) AND profile_name = '' AND given_name = ''
                     AND family_name = '' AND preferred_username = '' AND picture = '')))
        OR (status = 'declined' AND authorized_user_id IS NULL AND profile_name = '' AND given_name = ''
            AND family_name = '' AND preferred_username = '' AND picture = '' AND phone_number = ''
            AND NOT write_allowed AND NOT phone_shared AND approved_at IS NULL AND declined_at IS NOT NULL)
        OR (status = 'expired' AND authorized_user_id IS NULL AND profile_name = '' AND given_name = ''
            AND family_name = '' AND preferred_username = '' AND picture = '' AND phone_number = ''
            AND NOT write_allowed AND NOT phone_shared AND approved_at IS NULL AND declined_at IS NULL)
    );
