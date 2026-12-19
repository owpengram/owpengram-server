ALTER TABLE public.suggested_post_approvals
    DROP CONSTRAINT IF EXISTS suggested_post_approvals_escrow_check;
ALTER TABLE public.suggested_post_approvals
    DROP COLUMN IF EXISTS escrow_stars;
