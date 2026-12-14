-- Back to the previous default prices for plans still on the defaults; the
-- 1-month plan is disabled rather than deleted (issued payment forms keep
-- their plan snapshot), unless it was edited in the admin panel.
UPDATE public.premium_plans AS p
SET amount_stars = v.amount_stars, version = p.version + 1, updated_at = now()
FROM (VALUES (3, 750), (6, 1300), (12, 2400)) AS v(months, amount_stars)
WHERE p.months = v.months AND p.managed_by = 'config' AND p.amount_stars <> v.amount_stars;

UPDATE public.premium_plans
SET enabled = false, version = version + 1, updated_at = now()
WHERE months = 1 AND managed_by = 'config' AND enabled;
