package memory

import (
	"context"
	"time"

	"telesrv/internal/domain"
)

// SetChannelHistoryTTL changes the auto-delete timer of a channel or
// supergroup and posts a messageActionSetMessagesTTL service message
// (wave3-small), like the postgres store.
func (s *ChannelStore) SetChannelHistoryTTL(_ context.Context, userID, channelID int64, period int, date int) (domain.SetChannelHistoryTTLResult, error) {
	if userID == 0 || channelID == 0 || period < 0 {
		return domain.SetChannelHistoryTTLResult{}, domain.ErrChannelInvalid
	}
	if date == 0 {
		date = int(time.Now().Unix())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	channel, err := s.channelForMemberLocked(userID, channelID)
	if err != nil {
		return domain.SetChannelHistoryTTLResult{}, err
	}
	if !canChangeChannelInfo(s.members[channelID][userID]) {
		return domain.SetChannelHistoryTTLResult{}, domain.ErrChannelAdminRequired
	}
	out := domain.SetChannelHistoryTTLResult{Channel: cloneChannel(channel)}
	if channel.TTLPeriod != period {
		channel.TTLPeriod = period
		s.channels[channelID] = channel
		msg, event := s.appendChannelServiceMessageLocked(channelID, userID, date, domain.ChannelMessageAction{
			Type:      domain.ChannelActionSetMessagesTTL,
			TTLPeriod: period,
		})
		channel = s.channels[channelID]
		channel.TopMessageID = msg.ID
		channel.Pts = event.Pts
		s.channels[channelID] = channel
		s.upsertChannelDialogLocked(userID, channel, msg, true)
		out = domain.SetChannelHistoryTTLResult{Channel: cloneChannel(channel), Changed: true, Message: cloneChannelMessage(msg), Event: cloneChannelEvent(event)}
	}
	out.Recipients = s.activeMemberIDsLocked(channelID, 0, 0)
	return out, nil
}

// ClaimExpiredChannelMessages returns the expired channel messages grouped
// per channel, as the postgres store does.
func (s *ChannelStore) ClaimExpiredChannelMessages(_ context.Context, now, limit int) ([]domain.DeleteChannelMessagesRequest, error) {
	if now <= 0 || limit <= 0 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []domain.DeleteChannelMessagesRequest{}
	count := 0
	for channelID, msgs := range s.messages {
		channel := s.channels[channelID]
		var ids []int
		for _, msg := range msgs {
			if msg.ExpiresAt > 0 && msg.ExpiresAt <= now && count < limit {
				ids = append(ids, msg.ID)
				count++
			}
		}
		if len(ids) > 0 {
			out = append(out, domain.DeleteChannelMessagesRequest{UserID: channel.CreatorUserID, ChannelID: channelID, Date: now, IDs: ids})
		}
	}
	return out, nil
}
