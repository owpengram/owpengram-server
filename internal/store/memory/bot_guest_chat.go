package memory

import (
	"context"

	"telesrv/internal/domain"
)

// SetBotGuestChat turns guest mode (user.bot_guestchat) on or off and bumps
// bot_info_version. wave5-guest
func (s *BotStore) SetBotGuestChat(_ context.Context, botUserID int64, enabled bool) (int, error) {
	return s.editProfile(botUserID, func(p *domain.BotProfile) { p.GuestChat = enabled })
}
