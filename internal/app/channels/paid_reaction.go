package channels

import (
	"context"

	"telesrv/internal/domain"
)

// Paid reactions (messages.sendPaidReaction), ported from gramsrv. The store
// methods are optional extensions so test fakes of the channel store need not
// implement them.

type paidReactionStore interface {
	AddChannelMessagePaidReaction(ctx context.Context, req domain.SendChannelPaidReactionRequest) (domain.ChannelMessagePaidReactionResult, error)
}

type paidReactionReplayStore interface {
	ReplayChannelMessagePaidReaction(ctx context.Context, req domain.SendChannelPaidReactionRequest) (domain.ChannelMessagePaidReactionResult, bool, error)
}

// SendPaidReaction adds paid reaction stars to a broadcast channel message:
// payer debit, full channel credit, reaction accumulation and the random_id
// receipt commit atomically in the store.
func (s *Service) SendPaidReaction(ctx context.Context, userID int64, req domain.SendChannelPaidReactionRequest) (domain.ChannelMessagePaidReactionResult, error) {
	if s == nil || s.channels == nil || userID == 0 || req.ChannelID == 0 || req.MessageID <= 0 {
		return domain.ChannelMessagePaidReactionResult{}, domain.ErrChannelInvalid
	}
	if req.UserID == 0 {
		req.UserID = userID
	}
	if req.UserID != userID || req.MessageID > domain.MaxMessageBoxID || req.Stars <= 0 || req.Stars > domain.MaxPaidReactionStarsPerRequest || req.RandomID == 0 {
		return domain.ChannelMessagePaidReactionResult{}, domain.ErrChannelInvalid
	}
	store, ok := s.channels.(paidReactionStore)
	if !ok {
		return domain.ChannelMessagePaidReactionResult{}, domain.ErrReactionInvalid
	}
	return store.AddChannelMessagePaidReaction(ctx, req)
}

// ReplayPaidReaction reads a completed immutable receipt before mutable RPC
// access/send-as checks, so a lost successful response stays replayable.
// Stores without durable receipts report a miss.
func (s *Service) ReplayPaidReaction(ctx context.Context, userID int64, req domain.SendChannelPaidReactionRequest) (domain.ChannelMessagePaidReactionResult, bool, error) {
	if s == nil || s.channels == nil || userID == 0 || req.RandomID == 0 {
		return domain.ChannelMessagePaidReactionResult{}, false, domain.ErrChannelInvalid
	}
	if req.UserID == 0 {
		req.UserID = userID
	}
	if req.UserID != userID {
		return domain.ChannelMessagePaidReactionResult{}, false, domain.ErrChannelInvalid
	}
	replayer, ok := s.channels.(paidReactionReplayStore)
	if !ok {
		return domain.ChannelMessagePaidReactionResult{}, false, nil
	}
	return replayer.ReplayChannelMessagePaidReaction(ctx, req)
}
