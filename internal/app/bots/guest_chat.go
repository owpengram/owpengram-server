package bots

import (
	"context"

	"telesrv/internal/domain"
)

// wave5-guest: guest mode switch (user.bot_guestchat, Bot API
// supports_guest_queries).

type botGuestChatStore interface {
	SetBotGuestChat(ctx context.Context, botUserID int64, enabled bool) (int, error)
}

// SetGuestChat turns the bot's guest mode on or off. It returns the bumped
// bot_info_version.
func (s *Service) SetGuestChat(ctx context.Context, botUserID int64, enabled bool) (int, error) {
	if s == nil || botUserID == 0 {
		return 0, domain.ErrBotNotFound
	}
	store, ok := s.bots.(botGuestChatStore)
	if !ok {
		return 0, domain.ErrBotNotFound
	}
	version, err := store.SetBotGuestChat(ctx, botUserID, enabled)
	if err != nil {
		return 0, err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return version, nil
}
