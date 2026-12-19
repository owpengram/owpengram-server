package postgres

import (
	"context"
	"fmt"

	"telesrv/internal/domain"
)

// AppendGameScoreMessage posts the messageActionGameScore service message of
// a supergroup game as a reply to the game message (wave3-games). It is
// insertServiceMessage with a reply header.
func (s *ChannelStore) AppendGameScoreMessage(ctx context.Context, channelID, senderUserID int64, date int, action domain.ChannelMessageAction, reply *domain.MessageReply) (domain.SendChannelMessageResult, error) {
	if channelID == 0 || senderUserID == 0 || action.Type != domain.ChannelActionGameScore {
		return domain.SendChannelMessageResult{}, domain.ErrChannelInvalid
	}
	beginner, ok := s.db.(txBeginner)
	if !ok {
		return domain.SendChannelMessageResult{}, fmt.Errorf("append game score message: db does not support transactions")
	}
	tx, err := beginner.Begin(ctx)
	if err != nil {
		return domain.SendChannelMessageResult{}, fmt.Errorf("begin game score message: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	channel, err := getChannelByID(ctx, tx, channelID)
	if err != nil {
		return domain.SendChannelMessageResult{}, err
	}
	if channel.Broadcast {
		return domain.SendChannelMessageResult{}, domain.ErrChannelInvalid
	}
	msgID, err := s.msgIDs.NextChannelMessageID(ctx, channel.ID)
	if err != nil {
		return domain.SendChannelMessageResult{}, fmt.Errorf("allocate game score message id: %w", err)
	}
	pts, err := s.reserveChannelPts(ctx, tx, channel.ID)
	if err != nil {
		return domain.SendChannelMessageResult{}, fmt.Errorf("allocate game score pts: %w", err)
	}
	msg := domain.ChannelMessage{
		ChannelID:    channel.ID,
		ID:           msgID,
		SenderUserID: senderUserID,
		From:         domain.Peer{Type: domain.PeerTypeUser, ID: senderUserID},
		Date:         date,
		Action:       &action,
		ReplyTo:      reply,
		Pts:          pts,
	}
	event := domain.ChannelUpdateEvent{
		ChannelID:    channel.ID,
		Type:         domain.ChannelUpdateNewMessage,
		Pts:          pts,
		PtsCount:     1,
		Date:         date,
		Message:      msg,
		SenderUserID: senderUserID,
	}
	if err := insertChannelMessageTx(ctx, tx, msg); err != nil {
		return domain.SendChannelMessageResult{}, err
	}
	if err := insertChannelEventTx(ctx, tx, event); err != nil {
		return domain.SendChannelMessageResult{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE channels SET top_message_id = $2, pts = $3, updated_at = now() WHERE id = $1`, channel.ID, msgID, pts); err != nil {
		return domain.SendChannelMessageResult{}, fmt.Errorf("update game score top: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.SendChannelMessageResult{}, fmt.Errorf("commit game score message: %w", err)
	}
	channel.TopMessageID = msg.ID
	channel.Pts = pts
	recipients, _ := s.ListActiveChannelMemberIDs(ctx, senderUserID, channelID, 0)
	return domain.SendChannelMessageResult{Channel: channel, Message: msg, Event: event, Recipients: recipients}, nil
}
