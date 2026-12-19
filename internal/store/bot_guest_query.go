package store

import (
	"context"

	"telesrv/internal/domain"
)

// BotGuestQueryStore keeps guest mode queries (wave5-guest). A query is
// created when a user calls a guest bot and taken once by the bot's answer.
type BotGuestQueryStore interface {
	// CreateBotGuestQuery stores a new query. Expired rows may be dropped on
	// the way.
	CreateBotGuestQuery(ctx context.Context, query domain.BotGuestQuery) error
	// ClaimBotGuestQuery marks the bot's open query answered at now and
	// returns it. found is false when the id is unknown, belongs to another
	// bot, was answered already or expired.
	ClaimBotGuestQuery(ctx context.Context, botUserID, queryID int64, now int) (query domain.BotGuestQuery, found bool, err error)
	// ReleaseBotGuestQuery reopens a claimed query whose answer could not be
	// posted, so the bot can try again.
	ReleaseBotGuestQuery(ctx context.Context, botUserID, queryID int64) error
}
