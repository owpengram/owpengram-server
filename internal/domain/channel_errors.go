package domain

import (
	"errors"
	"fmt"
)

var (
	ErrChannelInvalid                 = errors.New("channel invalid")
	ErrChannelPrivate                 = errors.New("channel private")
	ErrChannelTitleInvalid            = errors.New("channel title invalid")
	ErrChannelUserBanned              = errors.New("user banned in channel")
	ErrChannelWriteForbidden          = errors.New("chat write forbidden")
	ErrChannelAdminRequired           = errors.New("chat admin required")
	ErrChannelNotModified             = errors.New("chat not modified")
	ErrChannelForumMissing            = errors.New("channel forum missing")
	ErrChannelMonoforumUnsupported    = errors.New("channel monoforum unsupported")
	ErrLinkNotModified                = errors.New("discussion link not modified")
	ErrChatDiscussionUnallowed        = errors.New("chat discussion unallowed")
	ErrBroadcastIDInvalid             = errors.New("broadcast id invalid")
	ErrMegagroupIDInvalid             = errors.New("megagroup id invalid")
	ErrMegagroupPrehistoryHidden      = errors.New("megagroup prehistory hidden")
	ErrChatPublicRequired             = errors.New("chat public required")
	ErrChannelUserCreator             = errors.New("channel user creator")
	ErrChannelRightForbidden          = errors.New("channel right forbidden")
	ErrPersistentTimestamp            = errors.New("persistent timestamp invalid")
	ErrInviteHashEmpty                = errors.New("invite hash empty")
	ErrInviteHashInvalid              = errors.New("invite hash invalid")
	ErrInviteHashExpired              = errors.New("invite hash expired")
	ErrInvitePermanent                = errors.New("chat invite permanent")
	ErrInviteRevokedMissing           = errors.New("invite revoked missing")
	ErrInviteRequestSent              = errors.New("invite request sent")
	ErrHideRequesterMissing           = errors.New("hide requester missing")
	ErrUsersTooMuch                   = errors.New("users too much")
	ErrUserAlreadyParticipant         = errors.New("user already participant")
	ErrUserKicked                     = errors.New("user kicked")
	ErrUserNotParticipant             = errors.New("user not participant")
	ErrBotGroupsBlocked               = errors.New("bot groups blocked")
	ErrReactionInvalid                = errors.New("reaction invalid")
	ErrReactionsTooMany               = errors.New("reactions too many")
	ErrSuggestedPostInvalid           = errors.New("suggested post invalid")
	ErrSuggestedPostAlreadyHandled    = errors.New("suggested post already handled")
	ErrSuggestedPostApprovalForbidden = errors.New("suggested post approval forbidden")

	// ErrChannelsAdminPublicTooMuch: the user already owns (is creator of) as
	// many public channels/supergroups as their public-link limit allows
	// (app config channels_public_limit_default/_premium). Wire error
	// CHANNELS_ADMIN_PUBLIC_TOO_MUCH; clients then call
	// channels.getAdminedPublicChannels to offer revoking a link.
	ErrChannelsAdminPublicTooMuch = errors.New("channels admin public too much")
)

// ErrChannelDeleted matches every ChannelDeletedError (errors.Is).
var ErrChannelDeleted = errors.New("channel deleted")

// ChannelDeletedError is returned by channel lookups when the channel row
// exists but was deleted. It also matches ErrChannelInvalid, so store and app
// code that treats "invalid" as "gone" keeps working unchanged. The RPC layer
// answers it like Telegram does for a deleted channel: CHANNEL_PRIVATE on
// per-channel methods and channelForbidden where a chat object is returned.
// Channel carries the deleted row (id, access hash, title, kind) for that.
type ChannelDeletedError struct {
	Channel Channel
}

func (e *ChannelDeletedError) Error() string { return "channel deleted" }

// Is makes errors.Is(err, ErrChannelDeleted) and errors.Is(err,
// ErrChannelInvalid) both true.
func (e *ChannelDeletedError) Is(target error) bool {
	return target == ErrChannelDeleted || target == ErrChannelInvalid
}

// NewChannelDeletedError wraps a deleted channel row.
func NewChannelDeletedError(channel Channel) error {
	channel.Deleted = true
	return &ChannelDeletedError{Channel: channel}
}

// DeletedChannelFromError returns the deleted channel row carried by err.
func DeletedChannelFromError(err error) (Channel, bool) {
	var deleted *ChannelDeletedError
	if !errors.As(err, &deleted) || deleted == nil || deleted.Channel.ID == 0 {
		return Channel{}, false
	}
	return deleted.Channel, true
}

// SlowModeWaitError carries the remaining wait seconds for a channel slow mode violation.
type SlowModeWaitError struct {
	Seconds int
}

func (e SlowModeWaitError) Error() string {
	if e.Seconds <= 0 {
		return "slowmode wait"
	}
	return fmt.Sprintf("slowmode wait %d seconds", e.Seconds)
}

// NewSlowModeWaitError creates a bounded slow mode wait error.
func NewSlowModeWaitError(seconds int) error {
	if seconds <= 0 {
		seconds = 1
	}
	return SlowModeWaitError{Seconds: seconds}
}

// SlowModeWaitSeconds extracts the wait duration from err.
func SlowModeWaitSeconds(err error) (int, bool) {
	var wait SlowModeWaitError
	if !errors.As(err, &wait) {
		return 0, false
	}
	if wait.Seconds <= 0 {
		return 1, true
	}
	return wait.Seconds, true
}
