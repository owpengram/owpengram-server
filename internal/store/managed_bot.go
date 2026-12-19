package store

import "context"

// ManagedBotStore is the optional BotStore capability behind managed bots
// (wave5-managed). The manager of a managed bot is written by
// CreateBotAccount from BotProfile.Managed.ManagerBotID; GetBot/GetBots
// return all of BotProfile.Managed.
type ManagedBotStore interface {
	// SetBotCanManageBots sets user.bot_can_manage_bots of a bot.
	SetBotCanManageBots(ctx context.Context, botUserID int64, allowed bool) error
	// SetManagedBotAccess replaces the access settings of a bot. userIDs is
	// already normalized (no owner, no duplicates, at most 10).
	SetManagedBotAccess(ctx context.Context, botUserID int64, restricted bool, userIDs []int64) error
}
