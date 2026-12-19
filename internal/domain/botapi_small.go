package domain

import "strings"

// wave3-small domain types.

// SetChannelHistoryTTLResult is a changed auto-delete timer of a channel or
// supergroup and the messageActionSetMessagesTTL service message it posted.
// Changed is false (and Message zero) when the period was already set.
type SetChannelHistoryTTLResult struct {
	Channel    Channel
	Changed    bool
	Message    ChannelMessage
	Event      ChannelUpdateEvent
	Recipients []int64
}

// DefaultGeneralForumTopicTitle is the General topic's title until an admin
// renames it.
const DefaultGeneralForumTopicTitle = "General"

// GeneralForumTopicState is the stored state of a forum's General topic
// (topic id 1): its title and whether it is closed or hidden.
type GeneralForumTopicState struct {
	Title  string
	Closed bool
	Hidden bool
}

// DefaultGeneralForumTopicState is the state of a General topic nobody
// edited: titled "General", open and visible.
func DefaultGeneralForumTopicState() GeneralForumTopicState {
	return GeneralForumTopicState{Title: DefaultGeneralForumTopicTitle}
}

// ApplyGeneralForumTopicEdit applies a channels.editForumTopic on the General
// topic the way Telegram does. Hiding also closes it and reopening also
// unhides it; the service message carries one flag, so a hide reads as
// "hidden" and a reopen as "reopened". The General topic has no custom
// icon: changing one is refused. An empty title is refused and an edit that
// changes nothing returns ErrChannelNotModified.
func ApplyGeneralForumTopicEdit(cur GeneralForumTopicState, req EditChannelForumTopicRequest) (GeneralForumTopicState, ChannelMessageAction, error) {
	next := cur
	if next.Title == "" {
		next.Title = DefaultGeneralForumTopicTitle
	}
	action := ChannelMessageAction{Type: ChannelActionTopicEdit}
	changed := false
	if req.IconEmojiID != nil && *req.IconEmojiID != 0 {
		return cur, ChannelMessageAction{}, ErrChannelInvalid
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			return cur, ChannelMessageAction{}, ErrChannelInvalid
		}
		if title != next.Title {
			next.Title = title
			action.Title = title
			changed = true
		}
	}
	if req.Hidden != nil && *req.Hidden != next.Hidden {
		hidden := *req.Hidden
		next.Hidden = hidden
		action.Hidden = &hidden
		changed = true
		if hidden {
			next.Closed = true
		}
	}
	if req.Closed != nil && *req.Closed != next.Closed {
		closed := *req.Closed
		next.Closed = closed
		changed = true
		if !closed {
			next.Hidden = false
		}
		if action.Hidden == nil {
			action.Closed = &closed
		}
	}
	if !changed {
		return cur, ChannelMessageAction{}, ErrChannelNotModified
	}
	return next, action, nil
}

// SetChannelSenderChatBanRequest bans or unbans a channel as a message sender
// in a supergroup or channel (channels.editBanned with an InputPeerChannel
// participant, Bot API banChatSenderChat / unbanChatSenderChat).
type SetChannelSenderChatBanRequest struct {
	UserID       int64
	ChannelID    int64
	SenderChatID int64
	Banned       bool
	Date         int
}

// SetChannelSenderChatBanResult reports the change. Changed is false when the
// channel already had that state (Telegram answers success either way).
type SetChannelSenderChatBanResult struct {
	Channel  Channel
	Changed  bool
	Previous ChannelMember
	Current  ChannelMember
}

// ChannelBannedSenderChat is one channel banned from sending in a chat.
type ChannelBannedSenderChat struct {
	ChannelID    int64
	SenderChatID int64
	KickedBy     int64
	Date         int
}

// BannedSenderChatMember is the participant shape of a banned sender chat
// (status kicked, every right banned) for the banned list and the admin log.
func BannedSenderChatMember(ban ChannelBannedSenderChat) ChannelMember {
	return ChannelMember{
		ChannelID:     ban.ChannelID,
		SenderChatID:  ban.SenderChatID,
		Status:        ChannelMemberKicked,
		InviterUserID: ban.KickedBy,
		LeftAt:        ban.Date,
		BannedRights:  ChannelBannedRights{ViewMessages: true},
	}
}

// CanBanChannelMembers reports whether member may ban in channel (creator,
// or admin with the ban right).
func CanBanChannelMembers(member ChannelMember) bool {
	if member.Status != ChannelMemberActive {
		return false
	}
	return member.Role == ChannelRoleCreator || (member.Role == ChannelRoleAdmin && member.AdminRights.BanUsers)
}
