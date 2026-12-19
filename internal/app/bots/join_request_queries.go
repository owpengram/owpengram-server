package bots

import (
	"context"

	"telesrv/internal/domain"
)

// wave5-joinq: join request queries (Bot API supports_join_request_queries,
// user.bot_guard). A bot with the setting on may be made a chat's guard bot.

type botJoinRequestQueriesStore interface {
	SetBotJoinRequestQueries(ctx context.Context, botUserID int64, enabled bool) (int, error)
}

// SetJoinRequestQueries turns join request queries on or off for a bot.
func (s *Service) SetJoinRequestQueries(ctx context.Context, botUserID int64, enabled bool) (int, error) {
	store, ok := s.bots.(botJoinRequestQueriesStore)
	if !ok || botUserID == 0 {
		return 0, domain.ErrBotInfoInvalid
	}
	version, err := store.SetBotJoinRequestQueries(ctx, botUserID, enabled)
	if err != nil {
		return 0, err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return version, nil
}
