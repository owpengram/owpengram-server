package memory

import (
	"context"

	"telesrv/internal/domain"
)

// wave5-joinq: whether a bot may be a chat's guard bot.

// SetBotJoinRequestQueries turns join request queries on or off for a bot.
func (s *BotStore) SetBotJoinRequestQueries(_ context.Context, botUserID int64, enabled bool) (int, error) {
	return s.editProfile(botUserID, func(p *domain.BotProfile) { p.JoinRequestQueries = enabled })
}
