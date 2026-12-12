-- Day notes on the admin Overview's statistics (cmd/telesrv-admin/stats_notes.go).
--
-- An operator marks a UTC day with a short explanation of its numbers, e.g.
-- "account count corrected after the abuse cleanup", so a dip or a spike in
-- the history keeps its reason. Several notes per day are allowed; they are
-- independent of server_stats_daily (a note can sit on a day the collector has
-- no row for) and are never touched by the collector.
CREATE TABLE IF NOT EXISTS public.server_stats_notes (
    id bigserial PRIMARY KEY,
    day date NOT NULL,
    text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 500),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    -- The admin panel actor who added it (operator username).
    created_by text DEFAULT '' NOT NULL
);

CREATE INDEX IF NOT EXISTS server_stats_notes_day_idx ON public.server_stats_notes (day, id);
