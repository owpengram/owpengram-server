package channels

import (
	"context"

	"telesrv/internal/domain"
)

// GetMessagesForBotForward is GetMessages without the privacy-mode filter
// (wave3-small): Telegram lets a bot forward or copy any message of a chat it
// is a member of by id, whatever it was shown in updates. Membership and the
// member's history boundary are still enforced by the store.
func (s *Service) GetMessagesForBotForward(ctx context.Context, userID, channelID int64, ids []int) (domain.ChannelHistory, error) {
	if s == nil || s.channels == nil || userID == 0 || channelID == 0 {
		return domain.ChannelHistory{}, domain.ErrChannelInvalid
	}
	if len(ids) > domain.MaxGetMessageIDs {
		return domain.ChannelHistory{}, domain.ErrChannelInvalid
	}
	for _, id := range ids {
		if id <= 0 || id > domain.MaxMessageBoxID {
			return domain.ChannelHistory{}, domain.ErrMessageIDInvalid
		}
	}
	return s.channels.GetChannelMessages(ctx, userID, channelID, ids)
}
