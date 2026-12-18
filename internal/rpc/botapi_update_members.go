package rpc

import (
	"context"
	"strconv"

	"telesrv/internal/domain"
)

// botAPIChatMemberStateFromChannel maps a channel membership row to the Bot
// API ChatMember status. A zero member (never joined) is "left".
func botAPIChatMemberStateFromChannel(userID int64, member domain.ChannelMember) domain.BotAPIChatMemberState {
	state := domain.BotAPIChatMemberState{UserID: userID, Status: domain.BotAPIChatMemberLeft}
	if member.UserID == 0 {
		return state
	}
	switch member.Status {
	case domain.ChannelMemberActive:
		switch member.Role {
		case domain.ChannelRoleCreator:
			state.Status = domain.BotAPIChatMemberCreator
			state.AdminRights = member.AdminRights
			state.Rank = member.Rank
		case domain.ChannelRoleAdmin:
			state.Status = domain.BotAPIChatMemberAdministrator
			state.AdminRights = member.AdminRights
			state.Rank = member.Rank
		default:
			if botAPIBannedRightsRestrict(member.BannedRights) {
				state.Status = domain.BotAPIChatMemberRestricted
				state.BannedRights = member.BannedRights
				state.IsMember = true
				state.UntilDate = member.BannedRights.UntilDate
			} else {
				state.Status = domain.BotAPIChatMemberMember
			}
		}
	case domain.ChannelMemberKicked, domain.ChannelMemberBanned:
		state.Status = domain.BotAPIChatMemberKicked
		state.UntilDate = member.BannedRights.UntilDate
	default:
		if botAPIBannedRightsRestrict(member.BannedRights) {
			state.Status = domain.BotAPIChatMemberRestricted
			state.BannedRights = member.BannedRights
			state.UntilDate = member.BannedRights.UntilDate
		}
	}
	return state
}

func botAPIBannedRightsRestrict(rights domain.ChannelBannedRights) bool {
	rights.UntilDate = 0
	return rights != (domain.ChannelBannedRights{})
}

// botAPIChannelMemberChanged tells bots about one membership change in a
// group or channel, as Telegram does:
//   - my_chat_member to the bot whose own membership changed;
//   - chat_member to every bot that is an administrator there (the store
//     drops it unless the bot named chat_member in allowed_updates).
//
// It runs on the Bot API enqueue dispatcher so the member's RPC is not slowed.
func (r *Router) botAPIChannelMemberChanged(ctx context.Context, actorUserID int64, channel domain.Channel, previous, current domain.ChannelMember, date int, viaJoinRequest bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || channel.ID == 0 || actorUserID == 0 {
		return
	}
	subject := current.UserID
	if subject == 0 {
		subject = previous.UserID
	}
	if subject == 0 {
		return
	}
	if date <= 0 {
		date = int(r.clock.Now().Unix())
	}
	oldState := botAPIChatMemberStateFromChannel(subject, previous)
	newState := botAPIChatMemberStateFromChannel(subject, current)
	if oldState.Status == newState.Status && oldState.AdminRights == newState.AdminRights &&
		oldState.BannedRights == newState.BannedRights && oldState.Rank == newState.Rank {
		return
	}
	chat := domain.Peer{Type: domain.PeerTypeChannel, ID: channel.ID}
	key := "ch:" + strconv.FormatInt(channel.ID, 10) + ":" + strconv.FormatInt(subject, 10) + ":" +
		strconv.Itoa(date) + ":" + string(oldState.Status) + ">" + string(newState.Status)
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		if isBot, err := r.botAPIKnownBot(jobCtx, subject); err == nil && isBot {
			mine := domain.BotAPIEvent{
				Key: key, Chat: chat, ActorUserID: actorUserID, Date: date,
				ChatMember: &domain.BotAPIChatMemberUpdate{Old: oldState, New: newState, ViaJoinRequest: viaJoinRequest},
			}
			r.enqueueBotAPIEvent(jobCtx, subject, domain.BotAPIUpdateMyChatMember, mine)
		}
		for _, botID := range r.botAPIChannelAdminBots(jobCtx, channel) {
			if botID == subject {
				continue
			}
			event := domain.BotAPIEvent{
				Key: key, Chat: chat, ActorUserID: actorUserID, Date: date,
				ChatMember: &domain.BotAPIChatMemberUpdate{Old: oldState, New: newState, ViaJoinRequest: viaJoinRequest},
			}
			r.enqueueBotAPIEvent(jobCtx, botID, domain.BotAPIUpdateChatMember, event)
		}
	})
}

// botAPIChannelAdminBots lists the bots that are administrators of channel:
// the ones Telegram sends chat_member, chat_join_request and reaction
// updates to.
func (r *Router) botAPIChannelAdminBots(ctx context.Context, channel domain.Channel) []int64 {
	if r == nil || r.deps.Channels == nil || channel.ID == 0 {
		return nil
	}
	botIDs, err := r.botAPIChannelBotCandidatesAny(ctx, channel)
	if err != nil {
		return nil
	}
	out := make([]int64, 0, len(botIDs))
	for _, botID := range botIDs {
		member, err := r.deps.Channels.GetParticipant(ctx, botID, channel.ID, botID)
		if err != nil || member.Status != domain.ChannelMemberActive {
			continue
		}
		if member.Role == domain.ChannelRoleAdmin || member.Role == domain.ChannelRoleCreator {
			out = append(out, botID)
		}
	}
	return out
}

// botAPIChannelBotCandidatesAny lists the bot members of a channel without a
// caller: the listing needs a member as viewer, so the creator is used.
func (r *Router) botAPIChannelBotCandidatesAny(ctx context.Context, channel domain.Channel) ([]int64, error) {
	viewer := channel.CreatorUserID
	if viewer == 0 {
		return nil, nil
	}
	return r.botAPIChannelBotCandidates(ctx, viewer, channel.ID)
}

// enqueueBotAPIChannelServiceMessage queues a channel service message (join,
// leave, title, photo, ...) for the bots in the channel, the same way an
// ordinary message is queued. The actor may have just left, so when the
// actor cannot list the members the creator is used instead.
func (r *Router) enqueueBotAPIChannelServiceMessage(ctx context.Context, actorUserID int64, channel domain.Channel, msg domain.ChannelMessage, event domain.ChannelUpdateEvent) {
	if r == nil || r.deps.BotAPIUpdates == nil || r.deps.Channels == nil || msg.ID <= 0 || msg.Action == nil || channel.ID == 0 {
		return
	}
	if msg.ChannelID == 0 {
		msg.ChannelID = channel.ID
	}
	res := domain.SendChannelMessageResult{Channel: channel, Message: msg, Event: event}
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		botIDs, err := r.botAPIChannelBotCandidates(jobCtx, actorUserID, channel.ID)
		if err != nil || len(botIDs) == 0 {
			botIDs, err = r.botAPIChannelBotCandidatesAny(jobCtx, channel)
			if err != nil {
				return
			}
		}
		r.enqueueBotAPIChannelMessageUpdateForBots(jobCtx, res, botIDs)
	})
}

// botAPIChannelMembersJoined reports a join, an invite or an approved join
// request to bots: the "X joined" service message and, for each new member,
// my_chat_member / chat_member. actorUserID is who did it (the inviter, or
// the member who joined).
func (r *Router) botAPIChannelMembersJoined(ctx context.Context, actorUserID int64, res domain.CreateChannelResult, viaJoinRequest bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || res.Channel.ID == 0 {
		return
	}
	if res.Message.ID > 0 && res.Message.Action != nil {
		r.enqueueBotAPIChannelServiceMessage(ctx, actorUserID, res.Channel, res.Message, res.Event)
	}
	date := res.Message.Date
	for _, member := range res.Members {
		if member.UserID == 0 || member.Status != domain.ChannelMemberActive {
			continue
		}
		r.botAPIChannelMemberChanged(ctx, actorUserID, res.Channel, domain.ChannelMember{}, member, date, viaJoinRequest)
	}
}

// botAPIChannelMemberLeft reports a member leaving on their own: the
// service message and my_chat_member / chat_member.
func (r *Router) botAPIChannelMemberLeft(ctx context.Context, userID int64, res domain.CreateChannelResult) {
	if r == nil || r.deps.BotAPIUpdates == nil || res.Channel.ID == 0 {
		return
	}
	if res.Message.ID > 0 && res.Message.Action != nil {
		r.enqueueBotAPIChannelServiceMessage(ctx, userID, res.Channel, res.Message, res.Event)
	}
	current := domain.ChannelMember{ChannelID: res.Channel.ID, UserID: userID, Status: domain.ChannelMemberLeft}
	for _, member := range res.Members {
		if member.UserID == userID {
			current = member
		}
	}
	// The store does not return the old row; a member who could leave was
	// at least an ordinary member.
	previous := domain.ChannelMember{ChannelID: res.Channel.ID, UserID: userID, Status: domain.ChannelMemberActive, Role: domain.ChannelRoleMember}
	r.botAPIChannelMemberChanged(ctx, userID, res.Channel, previous, current, res.Message.Date, false)
}

// botAPIPrivateBlockChanged sends my_chat_member to a bot a user blocked
// (member -> kicked) or unblocked (kicked -> member) in their private chat.
func (r *Router) botAPIPrivateBlockChanged(ctx context.Context, userID, botID int64, blocked bool) {
	if r == nil || r.deps.BotAPIUpdates == nil || userID == 0 || botID == 0 {
		return
	}
	member := domain.BotAPIChatMemberState{UserID: botID, Status: domain.BotAPIChatMemberMember}
	kicked := domain.BotAPIChatMemberState{UserID: botID, Status: domain.BotAPIChatMemberKicked}
	change := &domain.BotAPIChatMemberUpdate{Old: member, New: kicked}
	if !blocked {
		change = &domain.BotAPIChatMemberUpdate{Old: kicked, New: member}
	}
	date := int(r.clock.Now().Unix())
	event := domain.BotAPIEvent{
		Key:  "pm:" + strconv.FormatInt(userID, 10) + ":" + strconv.Itoa(date) + ":" + string(change.New.Status),
		Chat: domain.Peer{Type: domain.PeerTypeUser, ID: userID}, ActorUserID: userID, Date: date,
		ChatMember: change,
	}
	r.enqueueBotAPIEventAsync(ctx, botID, domain.BotAPIUpdateMyChatMember, event)
}

// botAPIChannelJoinRequested sends chat_join_request to the bots that are
// administrators with the right to invite users (Telegram's condition). The
// request link is shown when the request came through one.
func (r *Router) botAPIChannelJoinRequested(ctx context.Context, userID int64, channel domain.Channel, inviteHash string) {
	if r == nil || r.deps.BotAPIUpdates == nil || r.deps.Channels == nil || channel.ID == 0 || userID == 0 {
		return
	}
	date := int(r.clock.Now().Unix())
	r.botAPIEnqueueQueue.Enqueue(ctx, func(jobCtx context.Context) {
		adminIDs, err := r.deps.Channels.InviteAdminMemberIDs(jobCtx, channel.ID, domain.MaxChannelRealtimeFanout)
		if err != nil {
			return
		}
		request := &domain.BotAPIChatJoinRequest{UserID: userID}
		if inviteHash != "" {
			request.InviteLink = publicLinkWithBaseURL(r.cfg.PublicBaseURL, "+"+inviteHash)
		}
		for _, adminID := range adminIDs {
			if adminID == 0 || adminID == userID {
				continue
			}
			if isBot, err := r.botAPIKnownBot(jobCtx, adminID); err != nil || !isBot {
				continue
			}
			event := domain.BotAPIEvent{
				Key:  "jr:" + strconv.FormatInt(channel.ID, 10) + ":" + strconv.FormatInt(userID, 10) + ":" + strconv.Itoa(date),
				Chat: domain.Peer{Type: domain.PeerTypeChannel, ID: channel.ID}, ActorUserID: userID, Date: date,
				JoinRequest: request,
			}
			r.enqueueBotAPIEvent(jobCtx, adminID, domain.BotAPIUpdateChatJoinRequest, event)
		}
	})
}
