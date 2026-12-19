package memory

import (
	"context"

	"telesrv/internal/domain"
)

// wave5-managed: managed bot settings live on the stored BotProfile; like the
// other profile writes they bump bot_info_version.

// SetBotCanManageBots sets user.bot_can_manage_bots of a bot.
func (s *BotStore) SetBotCanManageBots(_ context.Context, botUserID int64, allowed bool) error {
	_, err := s.editProfile(botUserID, func(p *domain.BotProfile) {
		p.Managed.CanManageBots = allowed
	})
	return err
}

// SetManagedBotAccess replaces the access settings of a bot.
func (s *BotStore) SetManagedBotAccess(_ context.Context, botUserID int64, restricted bool, userIDs []int64) error {
	_, err := s.editProfile(botUserID, func(p *domain.BotProfile) {
		p.Managed.AccessRestricted = restricted
		p.Managed.AccessUserIDs = append([]int64(nil), userIDs...)
	})
	return err
}
