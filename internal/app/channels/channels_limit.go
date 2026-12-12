package channels

import (
	"context"

	"telesrv/internal/domain"
)

// joinedChannelStore is the optional store capability behind the channels
// membership limit. Both production backends implement it; focused test
// stores that do not simply run without the limit.
type joinedChannelStore interface {
	// CountJoinedChannels counts live channels/supergroups the user is an
	// active (not left, kicked or banned) member of.
	CountJoinedChannels(ctx context.Context, userID int64) (int, error)
}

// WithChannelsLimit enables Telegram's channels_limit: a user may be a
// member of at most defaultLimit channels/supergroups, or premiumLimit with
// Premium. Joining, accepting an invite and creating a channel at the limit
// fail with domain.ErrChannelsTooMuch (CHANNELS_TOO_MUCH); adding a user who
// is at the limit fails with domain.ErrUserChannelsTooMuch
// (USER_CHANNELS_TOO_MUCH). Members already above the limit stay members.
// Bots are exempt. Non-positive limits disable the check.
func WithChannelsLimit(defaultLimit, premiumLimit int, premium PremiumChecker) Option {
	return func(s *Service) {
		s.channelsLimitDefault = defaultLimit
		s.channelsLimitPremium = premiumLimit
		s.channelsLimitPremiumCheck = premium
	}
}

// ChannelsLimit returns the user's effective channel membership limit, or 0
// when the limit is disabled.
func (s *Service) ChannelsLimit(ctx context.Context, userID int64) int {
	if s == nil || s.channelsLimitDefault <= 0 {
		return 0
	}
	limit := s.channelsLimitDefault
	if s.channelsLimitPremiumCheck != nil && s.channelsLimitPremium > limit && s.channelsLimitPremiumCheck.PremiumActive(ctx, userID) {
		limit = s.channelsLimitPremium
	}
	return limit
}

// atChannelsLimit reports whether userID may not become a member of
// channelID because they are already at their channel membership limit.
// channelID 0 is a channel still being created. Someone who is already an
// active member of channelID is never at the limit for it (the operation is
// then a no-op or an "already participant" case handled by the store).
func (s *Service) atChannelsLimit(ctx context.Context, userID, channelID int64) (bool, error) {
	if s == nil || s.channels == nil || userID == 0 || s.channelsLimitDefault <= 0 {
		return false, nil
	}
	counter, ok := s.channels.(joinedChannelStore)
	if !ok {
		return false, nil
	}
	count, err := counter.CountJoinedChannels(ctx, userID)
	if err != nil {
		return false, err
	}
	if count < s.channelsLimitDefault {
		return false, nil
	}
	if count < s.ChannelsLimit(ctx, userID) {
		return false, nil
	}
	if s.isBotUser(ctx, userID) {
		return false, nil
	}
	if channelID != 0 {
		members, err := s.channels.FilterActiveChannelMemberIDs(ctx, channelID, []int64{userID})
		if err != nil {
			return false, err
		}
		if len(members) > 0 {
			return false, nil
		}
	}
	return true, nil
}

// checkChannelsLimit returns domain.ErrChannelsTooMuch when the acting user
// may not join (or create) one more channel.
func (s *Service) checkChannelsLimit(ctx context.Context, userID, channelID int64) error {
	at, err := s.atChannelsLimit(ctx, userID, channelID)
	if err != nil {
		return err
	}
	if at {
		return domain.ErrChannelsTooMuch
	}
	return nil
}

// CheckChannelsLimit is the exported form for other services (shared
// folders) that join channels on the user's behalf.
func (s *Service) CheckChannelsLimit(ctx context.Context, userID, channelID int64) error {
	return s.checkChannelsLimit(ctx, userID, channelID)
}

// checkJoinChannelLimit applies the limit to channels.joinChannel. Asking to
// join a channel that approves requests only files a request, which does
// not make the user a member, so it is not blocked.
func (s *Service) checkJoinChannelLimit(ctx context.Context, userID, channelID int64) error {
	at, err := s.atChannelsLimit(ctx, userID, channelID)
	if err != nil || !at {
		return err
	}
	if channel, err := s.channels.GetChannelByID(ctx, channelID); err == nil && channel.JoinRequest {
		return nil
	}
	return domain.ErrChannelsTooMuch
}

// checkImportInviteLimit applies the limit to messages.importChatInvite. The
// invite is only resolved when the user is at the limit: a link that needs
// admin approval files a request (no membership yet) and a link to a channel
// the user is already in is left to the store's "already participant" path.
func (s *Service) checkImportInviteLimit(ctx context.Context, userID int64, req domain.ImportChannelInviteRequest) error {
	at, err := s.atChannelsLimit(ctx, userID, 0)
	if err != nil || !at {
		return err
	}
	check, err := s.channels.CheckInvite(ctx, userID, req.Hash, req.Date)
	if err != nil {
		// Let ImportInvite report the invalid/expired link itself.
		return nil
	}
	if check.Already || check.Invite.RequestNeeded {
		return nil
	}
	return domain.ErrChannelsTooMuch
}

// filterInviteesAtChannelsLimit drops invitees who are already at their
// channel membership limit. When every invitee is at the limit it returns
// domain.ErrUserChannelsTooMuch, the error Telegram returns for adding such
// a user; with several invitees the others are still added.
func (s *Service) filterInviteesAtChannelsLimit(ctx context.Context, channelID int64, userIDs []int64) ([]int64, error) {
	if s == nil || s.channelsLimitDefault <= 0 || len(userIDs) == 0 {
		return userIDs, nil
	}
	out := make([]int64, 0, len(userIDs))
	for _, id := range userIDs {
		at, err := s.atChannelsLimit(ctx, id, channelID)
		if err != nil {
			return nil, err
		}
		if !at {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, domain.ErrUserChannelsTooMuch
	}
	return out, nil
}

func (s *Service) isBotUser(ctx context.Context, userID int64) bool {
	if s == nil || s.bots == nil {
		return false
	}
	_, found, err := s.bots.BotInfo(ctx, userID)
	return err == nil && found
}
