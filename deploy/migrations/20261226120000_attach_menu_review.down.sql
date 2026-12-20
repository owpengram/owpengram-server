-- Rows deleted by the up migration (system bots) are not restored.
DROP INDEX IF EXISTS public.attach_menu_bots_review_idx;
ALTER TABLE public.attach_menu_bots
    DROP CONSTRAINT IF EXISTS attach_menu_bots_review_status_check,
    DROP COLUMN IF EXISTS reviewed_at,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS promoted,
    DROP COLUMN IF EXISTS review_status;
