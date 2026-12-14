-- OwpenGram Login on email servers (release/EMAIL_IDENTITY_CONTRACT.md section 5):
-- the phone scope becomes an email scope, so an approved request with the
-- person's consent (phone_shared) carries the signup email instead of the
-- stand-in phone number, which is never sent to sites there.
ALTER TABLE public.telegram_login_requests
    ADD COLUMN email text DEFAULT ''::text NOT NULL;

ALTER TABLE public.telegram_login_requests
    DROP CONSTRAINT telegram_login_requests_consent_scope_check,
    DROP CONSTRAINT telegram_login_requests_claims_check,
    DROP CONSTRAINT telegram_login_requests_terminal_shape_check;

ALTER TABLE public.telegram_login_requests
    ADD CONSTRAINT telegram_login_requests_consent_scope_check CHECK (
        (NOT write_allowed OR 'telegram:bot_access' = ANY(requested_scopes))
        AND (NOT phone_shared OR 'phone' = ANY(requested_scopes))
        AND (phone_number = '' OR email = '')
        AND ((phone_shared AND (phone_number <> '' OR email <> ''))
             OR (NOT phone_shared AND phone_number = '' AND email = ''))
    ),
    ADD CONSTRAINT telegram_login_requests_claims_check CHECK (
        length(profile_name) <= 255 AND length(given_name) <= 255 AND length(family_name) <= 255
        AND length(preferred_username) <= 64 AND length(picture) <= 4096 AND length(phone_number) <= 32
        AND length(email) <= 254
    ),
    ADD CONSTRAINT telegram_login_requests_terminal_shape_check CHECK (
        (status = 'pending' AND authorized_user_id IS NULL AND profile_name = '' AND given_name = ''
            AND family_name = '' AND preferred_username = '' AND picture = '' AND phone_number = '' AND email = ''
            AND NOT write_allowed AND NOT phone_shared AND approved_at IS NULL AND declined_at IS NULL)
        OR (status = 'approved' AND authorized_user_id IS NOT NULL AND approved_at IS NOT NULL AND declined_at IS NULL
            AND (('profile' = ANY(requested_scopes) AND profile_name <> '' AND given_name <> '')
                 OR (NOT ('profile' = ANY(requested_scopes)) AND profile_name = '' AND given_name = ''
                     AND family_name = '' AND preferred_username = '' AND picture = '')))
        OR (status = 'declined' AND authorized_user_id IS NULL AND profile_name = '' AND given_name = ''
            AND family_name = '' AND preferred_username = '' AND picture = '' AND phone_number = '' AND email = ''
            AND NOT write_allowed AND NOT phone_shared AND approved_at IS NULL AND declined_at IS NOT NULL)
        OR (status = 'expired' AND authorized_user_id IS NULL AND profile_name = '' AND given_name = ''
            AND family_name = '' AND preferred_username = '' AND picture = '' AND phone_number = '' AND email = ''
            AND NOT write_allowed AND NOT phone_shared AND approved_at IS NULL AND declined_at IS NULL)
    );
