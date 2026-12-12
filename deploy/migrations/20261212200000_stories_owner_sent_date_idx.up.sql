-- Story posting limits (stories_sent_weekly/monthly_limit_*) count every story
-- an owner sent in a rolling window, deleted ones included; the existing owner
-- indexes are partial on deleted = false and cannot serve that.
CREATE INDEX IF NOT EXISTS stories_owner_sent_date_idx
    ON public.stories USING btree (owner_peer_type, owner_peer_id, date DESC);
