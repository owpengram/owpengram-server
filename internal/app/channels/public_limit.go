package channels

import (
	"context"

	"telesrv/internal/domain"
)

// PremiumChecker reports whether a user currently has Premium -- the same
// check every other default/premium two-tier limit uses
// (users.Service.PremiumActive).
type PremiumChecker interface {
	PremiumActive(ctx context.Context, userID int64) bool
}

// ownedPublicChannelStore is the optional store capability behind the
// public-link limit. Both production backends implement it; focused test
// stores that do not simply run without the limit.
type ownedPublicChannelStore interface {
	// CountOwnedPublicChannels counts live channels/supergroups the user is
	// the creator of that currently have an editable public username.
	CountOwnedPublicChannels(ctx context.Context, userID int64) (int, error)
	// ListOwnedPublicChannels lists the same set (newest first, bounded by
	// domain.MaxAdminedPublicChannels).
	ListOwnedPublicChannels(ctx context.Context, userID int64) ([]domain.Channel, error)
}

// WithPublicChannelsLimit enables Telegram's "public links" limit: a user
// may own (as creator) at most defaultLimit public channels/supergroups, or
// premiumLimit with Premium. Creating a channel never fails; making one
// public does (channels.checkUsername / channels.updateUsername), and so does
// transferring a public channel to an owner who is already at the limit.
// Non-positive limits disable the check.
//
// Only the editable username counts, exactly like the existing
// public_username membership index: collectible (Fragment-style) usernames
// are minted by the operator, not claimed by users, and do not count toward
// Telegram's limit either.
func WithPublicChannelsLimit(defaultLimit, premiumLimit int, premium PremiumChecker) Option {
	return func(s *Service) {
		s.publicLimitDefault = defaultLimit
		s.publicLimitPremium = premiumLimit
		s.premium = premium
	}
}

// PublicChannelsLimit returns the user's effective public-link limit, or 0
// when the limit is disabled.
func (s *Service) PublicChannelsLimit(ctx context.Context, userID int64) int {
	if s == nil || s.publicLimitDefault <= 0 {
		return 0
	}
	limit := s.publicLimitDefault
	if s.premium != nil && s.publicLimitPremium > limit && s.premium.PremiumActive(ctx, userID) {
		limit = s.publicLimitPremium
	}
	return limit
}

// CheckPublicChannelsLimit returns domain.ErrChannelsAdminPublicTooMuch when
// the user already owns as many public channels/supergroups as allowed, i.e.
// may not make one more public. Owners already above the limit keep their
// links; they just cannot add another.
func (s *Service) CheckPublicChannelsLimit(ctx context.Context, userID int64) error {
	if s == nil || s.channels == nil || userID == 0 {
		return nil
	}
	limit := s.PublicChannelsLimit(ctx, userID)
	if limit <= 0 {
		return nil
	}
	owned, ok := s.channels.(ownedPublicChannelStore)
	if !ok {
		return nil
	}
	count, err := owned.CountOwnedPublicChannels(ctx, userID)
	if err != nil {
		return err
	}
	if count >= limit {
		return domain.ErrChannelsAdminPublicTooMuch
	}
	return nil
}

// ListOwnedPublicChannels returns the public channels/supergroups the user
// created -- the channels.getAdminedPublicChannels list clients show in the
// "too many public links, revoke one" sheet. Stores without the owned-list
// capability fall back to the admined list.
func (s *Service) ListOwnedPublicChannels(ctx context.Context, userID int64) ([]domain.Channel, error) {
	if s == nil || s.channels == nil || userID == 0 {
		return nil, nil
	}
	if owned, ok := s.channels.(ownedPublicChannelStore); ok {
		return owned.ListOwnedPublicChannels(ctx, userID)
	}
	return s.channels.ListAdminedPublicChannels(ctx, userID)
}

// checkPublicLimitForClaim applies the public-link limit to a username claim
// on channelID (0 = a channel still being created). A channel that already
// has a username is already counted, so renaming it never trips the limit.
func (s *Service) checkPublicLimitForClaim(ctx context.Context, userID, channelID int64) error {
	if s == nil || s.channels == nil || s.publicLimitDefault <= 0 {
		return nil
	}
	if channelID != 0 {
		current, err := s.channels.GetChannelByID(ctx, channelID)
		if err != nil {
			return err
		}
		if current.Username != "" {
			return nil
		}
	}
	return s.CheckPublicChannelsLimit(ctx, userID)
}
