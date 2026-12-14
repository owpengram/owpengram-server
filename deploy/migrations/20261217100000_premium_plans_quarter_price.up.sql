-- Default Premium prices at a quarter of Telegram's US prices, in Stars.
--
-- Telegram: $4.99 a month and $35.99 a year; as gifts, 3 months $14.99
-- and 6 months $19.99. A quarter: $1.25 a month, $9.00 a year ($0.75 a
-- month), $3.75 for 3 months and $5.00 for 6. Premium is sold for Stars
-- only, so the prices are converted at the default Stars packages' rate
-- ($0.0047 a Star: 1000 Stars = $4.70, 2500 Stars = $11.75) and rounded to
-- 5 Stars (3 months to exactly three single months, like Telegram's):
--
--    1 month    265 Stars  ($1.25)
--    3 months   795 Stars  ($3.74)
--    6 months  1065 Stars  ($5.01)
--   12 months  1915 Stars  ($9.00, $0.75 a month)
--
-- Only plans still on the built-in defaults (managed_by = 'config') change:
-- a plan edited in the admin panel keeps its price. The version bump makes
-- a payment form issued at the old price fail cleanly instead of charging
-- it. The new 1-month plan is added only while no plan was edited in the
-- panel (an operator with their own prices gets no plan they did not set).
UPDATE public.premium_plans AS p
SET amount_stars = v.amount_stars, version = p.version + 1, updated_at = now()
FROM (VALUES (3, 795), (6, 1065), (12, 1915)) AS v(months, amount_stars)
WHERE p.months = v.months AND p.managed_by = 'config' AND p.amount_stars <> v.amount_stars;

INSERT INTO public.premium_plans (months, duration_days, amount_stars, enabled, sort_order, label, version)
SELECT 1, 30, 265, true, 5, '1 month', 1
WHERE NOT EXISTS (SELECT 1 FROM public.premium_plans WHERE managed_by = 'admin')
ON CONFLICT (months) DO NOTHING;
