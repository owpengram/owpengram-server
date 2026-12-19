package channels

import (
	"context"

	"telesrv/internal/domain"
)

// wave3-small: sender chat bans (channels banned from send_as in a chat).
// The store capability is optional; without it the methods report
// ErrChannelInvalid / not banned.

type senderChatBanStore interface {
	SetChannelSenderChatBanned(ctx context.Context, req domain.SetChannelSenderChatBanRequest) (domain.SetChannelSenderChatBanResult, error)
	ChannelSenderChatBanned(ctx context.Context, channelID, senderChatID int64) (bool, error)
	ListChannelBannedSenderChats(ctx context.Context, channelID int64, limit int) ([]domain.ChannelBannedSenderChat, error)
	SenderChatChannels(ctx context.Context, ids []int64) ([]domain.Channel, error)
}

// SetSenderChatBanned bans or unbans a sender channel in a chat.
func (s *Service) SetSenderChatBanned(ctx context.Context, userID int64, req domain.SetChannelSenderChatBanRequest) (domain.SetChannelSenderChatBanResult, error) {
	store, ok := s.channels.(senderChatBanStore)
	if s == nil || !ok || userID == 0 {
		return domain.SetChannelSenderChatBanResult{}, domain.ErrChannelInvalid
	}
	req.UserID = userID
	return store.SetChannelSenderChatBanned(ctx, req)
}

// SenderChatBanned reports whether senderChatID may not send in channelID.
func (s *Service) SenderChatBanned(ctx context.Context, channelID, senderChatID int64) (bool, error) {
	store, ok := s.channels.(senderChatBanStore)
	if s == nil || !ok || channelID == 0 || senderChatID == 0 {
		return false, nil
	}
	return store.ChannelSenderChatBanned(ctx, channelID, senderChatID)
}

// ListBannedSenderChats lists the banned sender channels of a chat. Only an
// admin who may ban sees them.
func (s *Service) ListBannedSenderChats(ctx context.Context, userID, channelID int64, limit int) ([]domain.ChannelBannedSenderChat, error) {
	store, ok := s.channels.(senderChatBanStore)
	if s == nil || !ok {
		return nil, nil
	}
	view, err := s.GetChannel(ctx, userID, channelID)
	if err != nil {
		return nil, err
	}
	if view.Self.Role != domain.ChannelRoleCreator && view.Self.Role != domain.ChannelRoleAdmin {
		return nil, nil
	}
	return store.ListChannelBannedSenderChats(ctx, channelID, limit)
}

// SenderChatChannels loads banned sender channels for display.
func (s *Service) SenderChatChannels(ctx context.Context, ids []int64) ([]domain.Channel, error) {
	store, ok := s.channels.(senderChatBanStore)
	if s == nil || !ok || len(ids) == 0 {
		return nil, nil
	}
	return store.SenderChatChannels(ctx, ids)
}
