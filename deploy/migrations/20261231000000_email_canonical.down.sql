DROP INDEX IF EXISTS public.account_passwords_login_email_canonical_idx;
DROP INDEX IF EXISTS public.users_signup_email_canonical_idx;
DROP FUNCTION IF EXISTS public.owpg_email_canonical(text);
