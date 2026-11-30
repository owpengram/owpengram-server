-- Crypto donations were removed from the server (2026-11-30): nobody used
-- them. Drop /deposit from @premiumbot's command menu again (it was added by
-- 20260924150000_premiumbot_deposit_command) so the client's "/" autocomplete
-- no longer offers a command the bot stopped answering. The donation_* tables
-- stay in place, inert, per the convention in README.md.

UPDATE public.bots
SET commands = '[
        {"command": "start", "description": "open the Premium storefront"},
        {"command": "premium", "description": "buy Premium for yourself"},
        {"command": "gift", "description": "gift Premium to someone"},
        {"command": "status", "description": "check your Premium status"},
        {"command": "history", "description": "show your purchase history"},
        {"command": "claim", "description": "claim your free monthly Stars"},
        {"command": "help", "description": "show help"}
    ]'::jsonb,
    updated_at = now()
WHERE bot_user_id = 1250000017;

UPDATE public.users
SET bot_info_version = bot_info_version + 1,
    updated_at = now()
WHERE id = 1250000017;
