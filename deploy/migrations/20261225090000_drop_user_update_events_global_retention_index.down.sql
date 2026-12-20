-- Only statement in the file: CONCURRENTLY cannot run in a transaction block.
CREATE INDEX CONCURRENTLY IF NOT EXISTS user_update_events_retention_global_idx
    ON public.user_update_events (date, user_id, pts);
