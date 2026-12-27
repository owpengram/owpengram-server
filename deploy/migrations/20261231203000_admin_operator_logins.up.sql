-- When the built-in admin panel operator (the login backed by
-- TELESRV_ADMIN_UI_PASSWORD / _TOKEN, which has no admin_console_users row)
-- last signed in, so the Operators page can show it next to the named
-- operators, whose admin_console_users.last_login_at is set on login.
CREATE TABLE IF NOT EXISTS public.admin_operator_logins (
    username      text PRIMARY KEY,
    last_login_at timestamptz NOT NULL
);
