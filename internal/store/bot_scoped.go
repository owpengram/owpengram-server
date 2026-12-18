package store

import (
	"context"

	"telesrv/internal/domain"
)

// BotScopedStore keeps the bot settings that depend on the chat or language:
// command lists per (scope, language) bucket other than the default one (which
// stays on the bot profile), and menu buttons set for one user's private chat.
type BotScopedStore interface {
	// SetBotScopedCommands replaces one bucket; an empty list deletes it. It
	// bumps the bot's bot_info_version so clients refetch the bot info.
	SetBotScopedCommands(ctx context.Context, botUserID int64, bucket domain.BotCommandBucket, commands []domain.BotCommand) (newVersion int, err error)
	// GetBotScopedCommands returns the stored buckets among the given ones.
	GetBotScopedCommands(ctx context.Context, botUserID int64, buckets []domain.BotCommandBucket) (map[domain.BotCommandBucket][]domain.BotCommand, error)
	// SetBotUserMenuButton sets the menu button of one user's private chat with
	// the bot; BotMenuButtonDefault deletes it (back to the bot-wide button).
	SetBotUserMenuButton(ctx context.Context, botUserID, userID int64, button domain.BotMenuButton) error
	GetBotUserMenuButton(ctx context.Context, botUserID, userID int64) (domain.BotMenuButton, bool, error)
}
