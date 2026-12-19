package stargifts

import (
	"context"

	"telesrv/internal/domain"
)

// wave3-money: wallet reads split into available and pending. Optional on the
// lifecycle store (the postgres one implements it); without it a wallet reads
// as fully available, which is the behaviour before earnings holds existed.

type starsWalletStatusReader interface {
	BotStarsWalletStatus(ctx context.Context, botUserID int64, now int) (domain.StarsWalletStatus, error)
	ChannelStarsWalletStatus(ctx context.Context, channelID int64, now int) (domain.StarsWalletStatus, error)
}

// BotStarsWalletStatus returns a bot wallet's available/pending split.
func (s *Service) BotStarsWalletStatus(ctx context.Context, botUserID int64, now int) (domain.StarsWalletStatus, error) {
	if s == nil || s.lifecycle == nil {
		return domain.StarsWalletStatus{}, nil
	}
	if reader, ok := s.lifecycle.(starsWalletStatusReader); ok {
		return reader.BotStarsWalletStatus(ctx, botUserID, now)
	}
	balance, err := s.lifecycle.BotStarsBalance(ctx, botUserID)
	if err != nil {
		return domain.StarsWalletStatus{}, err
	}
	revenue, err := s.lifecycle.BotStarsOverallRevenue(ctx, botUserID)
	if err != nil {
		return domain.StarsWalletStatus{}, err
	}
	return domain.StarsWalletStatus{Balance: balance, Available: balance, OverallRevenue: revenue}, nil
}

// ChannelStarsWalletStatus returns a channel wallet's available/pending split.
func (s *Service) ChannelStarsWalletStatus(ctx context.Context, channelID int64, now int) (domain.StarsWalletStatus, error) {
	if s == nil || s.lifecycle == nil {
		return domain.StarsWalletStatus{}, nil
	}
	if reader, ok := s.lifecycle.(starsWalletStatusReader); ok {
		return reader.ChannelStarsWalletStatus(ctx, channelID, now)
	}
	balance, err := s.lifecycle.ChannelStarsBalance(ctx, channelID)
	if err != nil {
		return domain.StarsWalletStatus{}, err
	}
	revenue, err := s.lifecycle.ChannelStarsOverallRevenue(ctx, channelID)
	if err != nil {
		return domain.StarsWalletStatus{}, err
	}
	return domain.StarsWalletStatus{Balance: balance, Available: balance, OverallRevenue: revenue}, nil
}

// ChannelStarsRevenueSeries returns the channel revenue chart series; empty
// without the postgres lifecycle store.
func (s *Service) ChannelStarsRevenueSeries(ctx context.Context, channelID int64, fromUnix, toUnix int) ([]domain.BotStarsRevenuePoint, error) {
	if s == nil || s.lifecycle == nil {
		return nil, nil
	}
	reader, ok := s.lifecycle.(interface {
		ChannelStarsRevenueSeries(ctx context.Context, channelID int64, fromUnix, toUnix int) ([]domain.BotStarsRevenuePoint, error)
	})
	if !ok {
		return nil, nil
	}
	return reader.ChannelStarsRevenueSeries(ctx, channelID, fromUnix, toUnix)
}
