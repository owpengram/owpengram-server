package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// News-only channel subscriptions (Layer 235-237, channel.in_news).
//
// in_news is per viewer and only meaningful on a broadcast channel the viewer
// has left: the channel is followed in the News feed without sitting in the
// chat list, and the client counts it as participation. The subscription is
// kept outside channel_members (store.FeedStore), so membership counts, post
// fanout and the admin log are unchanged; the projection adds left + in_news
// to the viewer's channel objects (applyNewsSubscriptionsToChats).
//
// News-only subscriptions are limited to public channels: a private channel
// the account is not a member of is not readable through the existing
// public-preview path (getChannels, getChannelDifference, history), so
// joinChannel(for_news) on a private channel falls back to an ordinary join and
// editChannelNews refuses it.

// applyNewsSubscriptionsToChats sets in_news on the viewer's left broadcast
// channels it follows news-only. Called from applyPeerReadModels, so every
// response that projects channels through it carries the flag.
func (r *Router) applyNewsSubscriptionsToChats(ctx context.Context, viewerUserID int64, chats []tg.ChatClass) {
	if r.deps.Feed == nil || viewerUserID == 0 || len(chats) == 0 {
		return
	}
	var ids []int64
	for _, chat := range chats {
		if ch, ok := chat.(*tg.Channel); ok && ch.Broadcast && ch.Left && !ch.Min {
			ids = append(ids, ch.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	subscribed, err := r.deps.Feed.NewsSubscribedChannels(ctx, viewerUserID, ids)
	if err != nil {
		if r.log != nil {
			r.log.Warn("feed: load news subscriptions for projection failed", zap.Error(err))
		}
		return
	}
	for _, chat := range chats {
		if ch, ok := chat.(*tg.Channel); ok && ch.Broadcast && ch.Left && !ch.Min && subscribed[ch.ID] {
			ch.SetInNews(true)
		}
	}
}

func (r *Router) clearNewsSubscription(ctx context.Context, userID, channelID int64) {
	if r.deps.Feed == nil || userID == 0 || channelID == 0 {
		return
	}
	if _, err := r.deps.Feed.RemoveNewsSubscription(ctx, userID, channelID); err != nil && r.log != nil {
		r.log.Warn("feed: clear news subscription failed", zap.Error(err))
	}
}

// newsChannelUpdates is the Updates answer of a news subscription change: the
// channel as the viewer now sees it (left, with in_news when subscribed).
func (r *Router) newsChannelUpdates(ctx context.Context, userID int64, channel domain.Channel) *tg.Updates {
	var chat tg.ChatClass
	if view, err := r.deps.Channels.GetChannel(ctx, userID, channel.ID); err == nil {
		chat = tgChannelChatForView(userID, view)
	} else {
		chat = tgChannelChat(userID, channel, &domain.ChannelMember{
			ChannelID: channel.ID,
			UserID:    userID,
			Role:      domain.ChannelRoleMember,
			Status:    domain.ChannelMemberLeft,
		})
	}
	chats := []tg.ChatClass{chat}
	r.applyPeerReadModels(ctx, userID, nil, chats)
	return &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateChannel{ChannelID: channel.ID}},
		Users:   []tg.UserClass{},
		Chats:   chats,
		Date:    int(r.clock.Now().Unix()),
	}
}

func newsChannelEligible(ch domain.Channel) bool {
	return ch.Broadcast && !ch.Megagroup && !ch.Deleted && ch.Username != ""
}

// onChannelsJoinChannelForNews handles channels.joinChannel(for_news): a
// news-only subscription instead of membership.
func (r *Router) onChannelsJoinChannelForNews(ctx context.Context, input tg.InputChannelClass) (tg.MessagesChatInviteJoinResultClass, error) {
	if r.deps.Channels == nil || r.deps.Feed == nil {
		return r.onChannelsJoinChannel(ctx, input)
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	ref, ok := inputChannelRef(input)
	if !ok {
		return nil, channelInvalidErr(domain.ErrChannelInvalid)
	}
	channel, err := r.deps.Channels.GetJoinableChannel(ctx, userID, ref.ID)
	if err != nil {
		return nil, channelInvalidErr(err)
	}
	if ref.CheckAccessHash && !inputChannelAccessHashMatches(ref, channel) {
		return nil, channelInvalidErr(domain.ErrChannelPrivate)
	}
	if !newsChannelEligible(channel) {
		return r.onChannelsJoinChannel(ctx, input)
	}
	member, err := r.deps.Channels.GetParticipant(ctx, userID, channel.ID, userID)
	if err == nil {
		switch {
		case member.Status == domain.ChannelMemberActive:
			return nil, tgerr400("USER_ALREADY_PARTICIPANT")
		case member.Status == domain.ChannelMemberKicked || member.Status == domain.ChannelMemberBanned || member.BannedRights.ViewMessages:
			return nil, tgerr400("USER_BANNED_IN_CHANNEL")
		}
	}
	added, err := r.deps.Feed.AddNewsSubscription(ctx, userID, channel.ID, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, internalErr()
	}
	if !added {
		// The client answers this by re-reading its own participant state.
		return nil, tgerr400("USER_ALREADY_PARTICIPANT")
	}
	r.recordChannelStateForUser(ctx, userID, channel.ID, true)
	return &tg.MessagesChatInviteJoinResultOk{Updates: r.newsChannelUpdates(ctx, userID, channel)}, nil
}

// leaveNewsOnlyChannel drops the account's news-only subscription. handled is
// true when the account was not a member, so the subscription was all there
// was to leave.
func (r *Router) leaveNewsOnlyChannel(ctx context.Context, userID, channelID int64) (*tg.Updates, bool, error) {
	if r.deps.Feed == nil {
		return nil, false, nil
	}
	removed, err := r.deps.Feed.RemoveNewsSubscription(ctx, userID, channelID)
	if err != nil {
		return nil, false, internalErr()
	}
	if !removed {
		return nil, false, nil
	}
	if member, err := r.deps.Channels.GetParticipant(ctx, userID, channelID, userID); err == nil && member.Status == domain.ChannelMemberActive {
		return nil, false, nil
	}
	channel, err := r.deps.Channels.GetJoinableChannel(ctx, userID, channelID)
	if err != nil {
		channel = domain.Channel{ID: channelID, Broadcast: true}
	}
	r.recordChannelStateForUser(ctx, userID, channelID, true)
	return r.newsChannelUpdates(ctx, userID, channel), true, nil
}

// newsSelfParticipant answers channels.getParticipant(self) for an account
// that is not a member. handled=false leaves the reply to the regular path:
// only a news-only subscription (channelParticipantSelf, the desktop
// client's in_news check) and an unsubscribed broadcast channel
// (USER_NOT_PARTICIPANT, what the client expects there) are answered here;
// supergroups keep their previous self reply (e.g. channelParticipantLeft).
func (r *Router) newsSelfParticipant(ctx context.Context, userID, channelID int64) (*tg.ChannelsChannelParticipant, bool, error) {
	if r.deps.Feed != nil {
		sub, ok, err := r.deps.Feed.GetNewsSubscription(ctx, userID, channelID)
		if err != nil {
			return nil, true, internalErr()
		}
		if ok {
			participant := &tg.ChannelParticipantSelf{UserID: userID, InviterID: userID, Date: sub.SubscribedAt}
			users := r.tgUsersForIDs(ctx, userID, []int64{userID})
			r.applyPeerReadModels(ctx, userID, users, nil)
			return &tg.ChannelsChannelParticipant{Participant: participant, Users: users, Chats: []tg.ChatClass{}}, true, nil
		}
	}
	if r.deps.Channels != nil {
		channel, err := r.deps.Channels.GetJoinableChannel(ctx, userID, channelID)
		if err == nil && channel.Broadcast && !channel.Megagroup {
			return nil, true, tgerr400("USER_NOT_PARTICIPANT")
		}
	}
	return nil, false, nil
}

// onChannelsEditChannelNews moves a member broadcast channel to the News feed
// (news=true: leave the chat list, keep a news-only subscription) or back
// (news=false: join as a member again).
func (r *Router) onChannelsEditChannelNews(ctx context.Context, req *tg.ChannelsEditChannelNewsRequest) (tg.UpdatesClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	if r.deps.Channels == nil || r.deps.Feed == nil {
		return nil, notImplementedErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	channelID, err := r.channelIDFromInput(ctx, userID, req.Channel)
	if err != nil {
		return nil, err
	}
	channel, err := r.deps.Channels.GetJoinableChannel(ctx, userID, channelID)
	if err != nil {
		return nil, channelInvalidErr(err)
	}
	if !channel.Broadcast || channel.Megagroup {
		return nil, channelInvalidErr(domain.ErrChannelInvalid)
	}
	member, memberErr := r.deps.Channels.GetParticipant(ctx, userID, channelID, userID)
	isMember := memberErr == nil && member.Status == domain.ChannelMemberActive
	_, subscribed, err := r.deps.Feed.GetNewsSubscription(ctx, userID, channelID)
	if err != nil {
		return nil, internalErr()
	}
	if req.News {
		if !isMember {
			if subscribed {
				return r.newsChannelUpdates(ctx, userID, channel), nil
			}
			return nil, tgerr400("USER_NOT_PARTICIPANT")
		}
		if member.Role == domain.ChannelRoleCreator {
			// Leaving would hand the channel over to another admin.
			return nil, tgerr400("USER_CREATOR")
		}
		if !newsChannelEligible(channel) {
			return nil, tgerr400("CHANNEL_PRIVATE")
		}
		added, err := r.deps.Feed.AddNewsSubscription(ctx, userID, channelID, int(r.clock.Now().Unix()))
		if err != nil {
			return nil, internalErr()
		}
		updates, err := r.leaveChannelAsMember(ctx, userID, channelID)
		if err != nil {
			if added {
				r.clearNewsSubscription(ctx, userID, channelID)
			}
			return nil, err
		}
		// The leave answer projects the channel as left; the subscription
		// makes it in_news.
		r.applyNewsSubscriptionsToChats(ctx, userID, updates.Chats)
		return updates, nil
	}
	if isMember {
		r.clearNewsSubscription(ctx, userID, channelID)
		view, err := r.deps.Channels.GetChannel(ctx, userID, channelID)
		if err != nil {
			return nil, channelInvalidErr(err)
		}
		chats := []tg.ChatClass{tgChannelChatForView(userID, view)}
		r.applyPeerReadModels(ctx, userID, nil, chats)
		return &tg.Updates{
			Updates: []tg.UpdateClass{&tg.UpdateChannel{ChannelID: channelID}},
			Users:   []tg.UserClass{},
			Chats:   chats,
			Date:    int(r.clock.Now().Unix()),
		}, nil
	}
	if !subscribed {
		return nil, tgerr400("USER_NOT_PARTICIPANT")
	}
	joined, err := r.onChannelsJoinChannel(ctx, req.Channel)
	if err != nil {
		return nil, err
	}
	ok, isOK := joined.(*tg.MessagesChatInviteJoinResultOk)
	if !isOK {
		return nil, internalErr()
	}
	return ok.Updates, nil
}
