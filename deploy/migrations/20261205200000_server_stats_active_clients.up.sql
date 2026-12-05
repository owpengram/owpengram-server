-- Which apps the active accounts use, per UTC day (internal/app/serverstats).
--
-- One row per account, day and kind of app it was active from: an account
-- active on both the Android app and the web client that day has two rows.
-- client is the app (android, desktop, web, ios, other); os is the system it
-- runs on (android, ios, windows, macos, linux, other), so phones on the web
-- client show up as web/android and web/ios.
CREATE TABLE IF NOT EXISTS public.server_stats_active_clients (
    day date NOT NULL,
    user_id bigint NOT NULL,
    client text NOT NULL,
    os text NOT NULL,
    PRIMARY KEY (day, user_id, client, os)
);
