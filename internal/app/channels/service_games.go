package channels

import (
	"context"

	"telesrv/internal/domain"
)

type gameScoreMessageStore interface {
	AppendGameScoreMessage(ctx context.Context, channelID, senderUserID int64, date int, action domain.ChannelMessageAction, reply *domain.MessageReply) (domain.SendChannelMessageResult, error)
}

// AppendGameScoreMessage posts "<user> scored N in <game>" in a supergroup
// as a reply to the game message (wave3-games).
func (s *Service) AppendGameScoreMessage(ctx context.Context, channelID, senderUserID int64, date int, action domain.ChannelMessageAction, reply *domain.MessageReply) (domain.SendChannelMessageResult, error) {
	if s == nil || s.channels == nil {
		return domain.SendChannelMessageResult{}, domain.ErrChannelInvalid
	}
	st, ok := s.channels.(gameScoreMessageStore)
	if !ok {
		return domain.SendChannelMessageResult{}, domain.ErrChannelInvalid
	}
	return st.AppendGameScoreMessage(ctx, channelID, senderUserID, date, action, reply)
}
