package memory

import (
	"context"

	"telesrv/internal/domain"
)

// AppendGameScoreMessage posts the messageActionGameScore service message of
// a supergroup game as a reply to the game message (wave3-games).
func (s *ChannelStore) AppendGameScoreMessage(_ context.Context, channelID, senderUserID int64, date int, action domain.ChannelMessageAction, reply *domain.MessageReply) (domain.SendChannelMessageResult, error) {
	if channelID == 0 || senderUserID == 0 || action.Type != domain.ChannelActionGameScore {
		return domain.SendChannelMessageResult{}, domain.ErrChannelInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.channels[channelID]
	if !ok || ch.Deleted || ch.Broadcast {
		return domain.SendChannelMessageResult{}, domain.ErrChannelInvalid
	}
	msgID := s.nextChannelMessageIDLocked(channelID)
	pts := s.nextChannelPtsLocked(channelID)
	msg := domain.ChannelMessage{
		ChannelID:    channelID,
		ID:           msgID,
		SenderUserID: senderUserID,
		From:         domain.Peer{Type: domain.PeerTypeUser, ID: senderUserID},
		Date:         date,
		Action:       &action,
		ReplyTo:      reply,
		Pts:          pts,
	}
	event := domain.ChannelUpdateEvent{
		ChannelID:    channelID,
		Type:         domain.ChannelUpdateNewMessage,
		Pts:          pts,
		PtsCount:     1,
		Date:         date,
		Message:      cloneChannelMessage(msg),
		SenderUserID: senderUserID,
	}
	s.messages[channelID] = append(s.messages[channelID], msg)
	s.appendChannelEventLocked(event)
	ch = s.channels[channelID]
	ch.TopMessageID = msg.ID
	ch.Pts = event.Pts
	s.channels[channelID] = ch
	return domain.SendChannelMessageResult{
		Channel:    ch,
		Message:    cloneChannelMessage(msg),
		Event:      event,
		Recipients: s.activeMemberIDsLocked(channelID, 0, 0),
	}, nil
}
