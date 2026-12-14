-- Encoded emails longer than the old width cannot survive the narrowing; the
-- owner-local email fact is dropped for them (the projection then falls back
-- to the target's "who can see my email" privacy).
UPDATE public.contacts SET contact_phone = '' WHERE length(contact_phone) > 32;
ALTER TABLE public.contacts ALTER COLUMN contact_phone TYPE character varying(32);
