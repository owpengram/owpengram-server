package rpc

import (
	"context"
	"errors"
	"strings"

	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// Bot API chat information: getChat, getChatMember, getChatAdministrators,
// getChatMemberCount, getUserProfilePhotos and getUserChatBoosts (wave2-chat).
//
// Read paths read the stores with the bot as the viewer, so the same
// visibility rules apply as for a human client. Error markers are mapped to
// Telegram's texts in internal/botapi (errors_chat.go there).

// Bot API chat error markers (texts in internal/botapi/errors_chat.go).
const (
	botAPIErrPrivateMemberStatus   = "BOTAPI_PRIVATE_MEMBER_STATUS"   // chat member status can't be changed in private chats
	botAPIErrOnlySupergroupChannel = "BOTAPI_ONLY_SUPERGROUP_CHANNEL" // method is available only in supergroup and channel chats
	botAPIErrOnlySupergroups       = "BOTAPI_ONLY_SUPERGROUPS"        // method is available only for supergroups
	botAPIErrNoPrivateAdmins       = "BOTAPI_NO_PRIVATE_ADMINS"       // there are no administrators in the private chat
	botAPIErrMemberListHidden      = "BOTAPI_MEMBER_LIST_INACCESSIBLE"
	botAPIErrPrivateTitle          = "BOTAPI_PRIVATE_TITLE"
	botAPIErrPrivateDescription    = "BOTAPI_PRIVATE_DESCRIPTION"
	botAPIErrPrivatePhoto          = "BOTAPI_PRIVATE_PHOTO"
	botAPIErrPrivatePermissions    = "BOTAPI_PRIVATE_PERMISSIONS"
	botAPIErrPrivateInvite         = "BOTAPI_PRIVATE_INVITE"
	botAPIErrPrivateJoinRequests   = "BOTAPI_PRIVATE_JOIN_REQUESTS"
	botAPIErrCantRestrictSelf      = "BOTAPI_CANT_RESTRICT_SELF"
	botAPIErrCantPromoteSelf       = "BOTAPI_CANT_PROMOTE_SELF"
	botAPIErrCantRemoveOwner       = "BOTAPI_CANT_REMOVE_OWNER"
	botAPIErrOwnerCustomTitle      = "BOTAPI_OWNER_CUSTOM_TITLE"
	botAPIErrNotAdministrator      = "BOTAPI_NOT_ADMINISTRATOR"
	botAPIErrCustomTitleRights     = "BOTAPI_CUSTOM_TITLE_RIGHTS"
	botAPIErrSubscriptionLinks     = "BOTAPI_SUBSCRIPTION_LINKS_UNSUPPORTED"
	botAPIErrUserNotFound          = "USER_NOT_FOUND"
	botAPIErrUserAdminInvalid      = "USER_ADMIN_INVALID"
)

// botAPIMaxAdministrators bounds getChatAdministrators (Client.cpp asks
// getSupergroupMembers for 100 administrators; an admin list never grows
// past that in Telegram).
const botAPIMaxAdministrators = 200

// botAPIRPCErr turns an MTProto handler error into a bare Bot API marker:
// the handlers answer tgerr errors ("rpc error code 400: CHAT_ADMIN_REQUIRED")
// and the gateway errors are bare codes.
func botAPIRPCErr(err error) error {
	if err == nil {
		return nil
	}
	if rpcErr, ok := tgerr.As(err); ok && rpcErr.Type != "" {
		switch rpcErr.Type {
		case "CHANNEL_INVALID", "CHANNEL_PRIVATE", "PEER_ID_INVALID":
			return errors.New("CHAT_ID_INVALID")
		}
		return errors.New(rpcErr.Type)
	}
	return err
}

// botAPIChannelKind is the Bot API name of a channel's chat type in the
// "bot is not a member of the ... chat" texts.
func botAPIChannelKind(channel domain.Channel) string {
	if channel.Broadcast && !channel.Megagroup {
		return "CHANNEL"
	}
	return "SUPERGROUP"
}

// botAPIChatChannel loads a supergroup or channel for the bot. With
// requireMember the bot must be an active member (every method but getChat
// and getChatMember about the bot itself): a bot that left a public chat
// gets 403 "bot is not a member of the ... chat", a kicked bot 403 "bot was
// kicked from the ... chat", and a private chat it cannot see is "chat not
// found" (Client.cpp check_chat_access).
func (r *Router) botAPIChatChannel(ctx context.Context, botID, channelID int64, requireMember bool) (domain.ChannelView, error) {
	if r.deps.Channels == nil || channelID <= 0 {
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	view, err := r.deps.Channels.GetChannel(ctx, botID, channelID)
	if err != nil {
		if mapped, ok := r.botAPIChannelAccessErr(ctx, channelID, err); ok {
			return domain.ChannelView{}, mapped
		}
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	if view.Channel.ID == 0 || view.Channel.Deleted {
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	kind := botAPIChannelKind(view.Channel)
	if view.Forbidden || view.Self.Status == domain.ChannelMemberKicked || view.Self.BannedRights.ViewMessages {
		return domain.ChannelView{}, errors.New(botAPIErrBotKicked + "_FROM_" + kind)
	}
	if requireMember && view.Self.Status != domain.ChannelMemberActive {
		return domain.ChannelView{}, errors.New(botAPIErrBotNotMember + "_OF_" + kind)
	}
	return view, nil
}

// botAPIChannelIsAdmin reports whether the bot administers the channel.
func botAPIChannelIsAdmin(view domain.ChannelView) bool {
	return view.Self.Status == domain.ChannelMemberActive &&
		(view.Self.Role == domain.ChannelRoleCreator || view.Self.Role == domain.ChannelRoleAdmin)
}

// botAPICanEditAdmin is ChatMemberAdministrator.can_be_edited: the bot owns
// the chat, or it may add admins and promoted this one itself.
func botAPICanEditAdmin(view domain.ChannelView, botID int64, member domain.ChannelMember) bool {
	if view.Self.Role == domain.ChannelRoleCreator {
		return true
	}
	return view.Self.Role == domain.ChannelRoleAdmin && view.Self.AdminRights.AddAdmins && member.InviterUserID == botID
}

// botAPIChatUser loads a user for a user_id parameter: "user not found"
// when no such account exists.
func (r *Router) botAPIChatUser(ctx context.Context, botID, userID int64) (domain.User, error) {
	if r.deps.Users == nil || userID <= 0 {
		return domain.User{}, errors.New(botAPIErrUserNotFound)
	}
	user, found, err := r.deps.Users.ByID(ctx, botID, userID)
	if err != nil {
		return domain.User{}, err
	}
	if !found || user.ID == 0 {
		return domain.User{}, errors.New(botAPIErrUserNotFound)
	}
	return user, nil
}

// botAPIChatMemberFrom projects a stored membership the way TDLib reports
// chatMember statuses to the Bot API.
func botAPIChatMemberFrom(view domain.ChannelView, botID int64, member domain.ChannelMember, user domain.User) domain.BotAPIChatMember {
	out := domain.BotAPIChatMember{
		User:      user,
		Broadcast: view.Channel.Broadcast && !view.Channel.Megagroup,
	}
	switch {
	case member.Role == domain.ChannelRoleCreator && member.Status == domain.ChannelMemberActive:
		out.Status = domain.BotAPIChatMemberCreator
		out.IsAnonymous = member.AdminRights.Anonymous
		out.CustomTitle = member.Rank
	case member.Role == domain.ChannelRoleAdmin && member.Status == domain.ChannelMemberActive:
		out.Status = domain.BotAPIChatMemberAdministrator
		out.AdminRights = member.AdminRights
		out.IsAnonymous = member.AdminRights.Anonymous
		out.CustomTitle = member.Rank
		out.CanBeEdited = botAPICanEditAdmin(view, botID, member)
	case member.Status == domain.ChannelMemberKicked || member.BannedRights.ViewMessages:
		out.Status = domain.BotAPIChatMemberKicked
		out.UntilDate = member.BannedRights.UntilDate
	case member.Status == domain.ChannelMemberBanned:
		out.Status = domain.BotAPIChatMemberRestricted
		out.BannedRights = member.BannedRights
		out.UntilDate = member.BannedRights.UntilDate
		out.CustomTitle = member.Rank
	case member.Status == domain.ChannelMemberActive && member.BannedRights != (domain.ChannelBannedRights{}):
		out.Status = domain.BotAPIChatMemberRestricted
		out.IsMember = true
		out.BannedRights = member.BannedRights
		out.UntilDate = member.BannedRights.UntilDate
		out.CustomTitle = member.Rank
	case member.Status == domain.ChannelMemberActive:
		out.Status = domain.BotAPIChatMemberMember
		out.CustomTitle = member.Rank
	default:
		out.Status = domain.BotAPIChatMemberLeft
	}
	return out
}

// BotAPIGetChatMember implements getChatMember. It answers for any user id,
// also for users who never talked to the bot (subscription checks): a user
// with no membership is "left". In a channel only an administrator bot may
// look at other members ("member list is inaccessible" otherwise).
func (r *Router) BotAPIGetChatMember(ctx context.Context, botID, chatID, userID int64) (domain.BotAPIChatMember, error) {
	if r == nil || botID == 0 {
		return domain.BotAPIChatMember{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.BotAPIChatMember{}, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return domain.BotAPIChatMember{}, err
		}
		user, err := r.botAPIChatUser(ctx, botID, userID)
		if err != nil {
			return domain.BotAPIChatMember{}, err
		}
		status := domain.BotAPIChatMemberLeft
		if userID == peer.ID || userID == botID {
			status = domain.BotAPIChatMemberMember
		}
		return domain.BotAPIChatMember{User: user, Status: status}, nil
	}
	self := userID == botID
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, !self)
	if err != nil {
		return domain.BotAPIChatMember{}, err
	}
	if !self && view.Channel.Broadcast && !view.Channel.Megagroup && !botAPIChannelIsAdmin(view) {
		return domain.BotAPIChatMember{}, errors.New(botAPIErrMemberListHidden)
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIChatMember{}, err
	}
	if self {
		return botAPIChatMemberFrom(view, botID, view.Self, user), nil
	}
	member, err := r.deps.Channels.GetParticipant(ctx, botID, peer.ID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotParticipant) {
			return domain.BotAPIChatMember{User: user, Status: domain.BotAPIChatMemberLeft, Broadcast: view.Channel.Broadcast && !view.Channel.Megagroup}, nil
		}
		if mapped, ok := r.botAPIChannelAccessErr(ctx, peer.ID, err); ok {
			return domain.BotAPIChatMember{}, mapped
		}
		return domain.BotAPIChatMember{}, err
	}
	return botAPIChatMemberFrom(view, botID, member, user), nil
}

// BotAPIGetChatAdministrators implements getChatAdministrators: the owner
// and the administrators, other bots left out as in the Bot API.
func (r *Router) BotAPIGetChatAdministrators(ctx context.Context, botID, chatID int64) ([]domain.BotAPIChatMember, error) {
	if r == nil || botID == 0 {
		return nil, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return nil, err
		}
		return nil, errors.New(botAPIErrNoPrivateAdmins)
	}
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, true)
	if err != nil {
		return nil, err
	}
	if view.Channel.Broadcast && !view.Channel.Megagroup && !botAPIChannelIsAdmin(view) {
		return nil, errors.New(botAPIErrMemberListHidden)
	}
	list, err := r.deps.Channels.GetParticipants(ctx, botID, peer.ID, domain.ChannelParticipantsFilter{Kind: domain.ChannelParticipantsAdmins}, 0, botAPIMaxAdministrators)
	if err != nil {
		if mapped, ok := r.botAPIChannelAccessErr(ctx, peer.ID, err); ok {
			return nil, mapped
		}
		return nil, err
	}
	ids := make([]int64, 0, len(list.Participants))
	for _, member := range list.Participants {
		ids = append(ids, member.UserID)
	}
	users := make(map[int64]domain.User, len(ids))
	for _, u := range list.Users {
		users[u.ID] = u
	}
	missing := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, ok := users[id]; !ok {
			missing = append(missing, id)
		}
	}
	for _, u := range r.domainUsersForIDs(ctx, botID, missing) {
		users[u.ID] = u
	}
	out := make([]domain.BotAPIChatMember, 0, len(list.Participants))
	for _, member := range list.Participants {
		if member.Role != domain.ChannelRoleCreator && member.Role != domain.ChannelRoleAdmin {
			continue
		}
		user, ok := users[member.UserID]
		if !ok || user.ID == 0 {
			continue
		}
		if user.Bot && user.ID != botID {
			continue
		}
		out = append(out, botAPIChatMemberFrom(view, botID, member, user))
	}
	return out, nil
}

// BotAPIGetChatMemberCount implements getChatMemberCount. A private chat has
// two members (one when the bot talks to itself), as in Client.cpp.
func (r *Router) BotAPIGetChatMemberCount(ctx context.Context, botID, chatID int64) (int, error) {
	if r == nil || botID == 0 {
		return 0, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return 0, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return 0, err
		}
		if peer.ID == botID {
			return 1, nil
		}
		return 2, nil
	}
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, true)
	if err != nil {
		return 0, err
	}
	return view.Channel.ParticipantsCount, nil
}

// botAPIPrivateChatUser checks that a private chat_id names a user the bot
// may know: the bot itself, a user who started it, or a member of a chat the
// bot is in. Anyone else is "chat not found", so a bot cannot probe ids.
func (r *Router) botAPIPrivateChatUser(ctx context.Context, botID, userID int64) (domain.User, error) {
	if r.deps.Users == nil {
		return domain.User{}, errors.New("CHAT_ID_INVALID")
	}
	user, found, err := r.deps.Users.ByID(ctx, botID, userID)
	if err != nil {
		return domain.User{}, err
	}
	if !found || user.ID == 0 {
		return domain.User{}, errors.New("CHAT_ID_INVALID")
	}
	if userID == botID {
		return user, nil
	}
	started, err := r.botAPIUserStartedBot(ctx, botID, userID)
	if err != nil {
		return domain.User{}, err
	}
	if started {
		return user, nil
	}
	if r.deps.Channels != nil {
		common, err := r.deps.Channels.CommonChannels(ctx, botID, domain.CommonChannelsRequest{UserID: botID, TargetUserID: userID, Limit: 1, CountOnly: true})
		if err == nil && common.Count > 0 {
			return user, nil
		}
	}
	return domain.User{}, errors.New("CHAT_ID_INVALID")
}

// BotAPIGetChat implements getChat (ChatFullInfo). Private chats show what
// the user's privacy settings let the bot see, as users.getFullUser does;
// public supergroups and channels can be read without joining.
func (r *Router) BotAPIGetChat(ctx context.Context, botID, chatID int64) (domain.BotAPIChatFullInfo, error) {
	if r == nil || botID == 0 {
		return domain.BotAPIChatFullInfo{}, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.BotAPIChatFullInfo{}, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		return r.botAPIGetPrivateChat(ctx, botID, peer.ID)
	}
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, false)
	if err != nil {
		return domain.BotAPIChatFullInfo{}, err
	}
	channel := view.Channel
	out := domain.BotAPIChatFullInfo{
		Peer:                  peer,
		Channel:               &channel,
		MessageAutoDeleteTime: channel.TTLPeriod,
		MaxReactionCount:      channel.ReactionPolicy.UniqueReactionsLimit(),
	}
	if view.LinkedChatUsable && channel.LinkedChatID != 0 {
		out.LinkedChatID = -botAPIChannelChatIDBase - channel.LinkedChatID
	}
	if channel.Monoforum && channel.LinkedMonoforumID != 0 { // wave4-content: parent_chat
		if parent, err := r.deps.Channels.ResolveChannel(ctx, botID, channel.LinkedMonoforumID); err == nil && parent.Channel.ID != 0 {
			out.ParentChannel = &parent.Channel
		}
	}
	// The primary link is shown to administrators that may invite users.
	if invite := view.ExportedInvite; invite != nil && !invite.Revoked && invite.Hash != "" && botAPIChannelIsAdmin(view) {
		out.InviteLink = publicLinkWithBaseURL(r.cfg.PublicBaseURL, "+"+invite.Hash)
	}
	if channel.PhotoID != 0 && r.deps.Files != nil {
		if photo, found, err := r.deps.Files.GetPhoto(ctx, channel.PhotoID); err == nil && found {
			out.Photo = &photo
		}
	}
	if channel.PinnedMessageID > 0 && view.Self.Status == domain.ChannelMemberActive {
		if history, err := r.deps.Channels.GetMessages(ctx, botID, channel.ID, []int{channel.PinnedMessageID}); err == nil {
			for _, msg := range history.Messages {
				if msg.ID == channel.PinnedMessageID {
					pinned := botAPIMessageFromChannel(botID, msg)
					out.PinnedMessage = &pinned
					break
				}
			}
		}
	}
	r.botAPIGroupStickerSet(ctx, view, &out) // wave4-misc
	r.botAPIGuardBot(ctx, botID, view, &out) // wave5-joinq
	return out, nil
}

func (r *Router) botAPIGetPrivateChat(ctx context.Context, botID, userID int64) (domain.BotAPIChatFullInfo, error) {
	user, err := r.botAPIPrivateChatUser(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIChatFullInfo{}, err
	}
	visibility, err := r.userFullPrivacyVisibility(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIChatFullInfo{}, err
	}
	out := domain.BotAPIChatFullInfo{
		Peer:             domain.Peer{Type: domain.PeerTypeUser, ID: userID},
		User:             &user,
		MaxReactionCount: domain.DefaultMessageReactionsUniqMax,
	}
	if user.Deleted {
		return out, nil
	}
	// wave3-small: the chat's auto-delete timer.
	if ttlSvc, ok := r.deps.Messages.(historyTTLMessagesService); ok && r.deps.Messages != nil && userID != botID {
		if period, err := ttlSvc.GetPrivateHistoryTTL(ctx, botID, domain.Peer{Type: domain.PeerTypeUser, ID: userID}); err == nil {
			out.MessageAutoDeleteTime = period
		}
	}
	if visibility[domain.PrivacyKeyAbout] {
		out.Bio = strings.TrimSpace(user.About)
	}
	if visibility[domain.PrivacyKeyBirthday] {
		out.Birthday = user.Birthday
	}
	if !user.Bot && userID != botID {
		out.HasRestrictedVoiceAndVideo = !visibility[domain.PrivacyKeyVoiceMessages]
	}
	if visibility[domain.PrivacyKeyProfilePhoto] && user.PhotoID != 0 && r.deps.Files != nil {
		if photo, found, err := r.deps.Files.GetPhoto(ctx, user.PhotoID); err == nil && found {
			out.Photo = &photo
		}
	}
	if r.deps.Messages != nil && userID != botID {
		list, err := r.deps.Messages.GetHistory(ctx, botID, domain.MessageFilter{
			HasPeer:    true,
			Peer:       domain.Peer{Type: domain.PeerTypeUser, ID: userID},
			PinnedOnly: true,
			Limit:      1,
		})
		if err == nil {
			for _, msg := range list.Messages {
				if msg.Pinned && msg.Peer.Type == domain.PeerTypeUser && msg.Peer.ID == userID {
					pinned := msg
					out.PinnedMessage = &pinned
					break
				}
			}
		}
	}
	return out, nil
}

// BotAPIGetUserProfilePhotos implements getUserProfilePhotos: the user's
// profile photos, newest first, when their privacy settings show the
// profile photo to the bot (an empty list otherwise, like the album of a
// user whose photo is hidden).
func (r *Router) BotAPIGetUserProfilePhotos(ctx context.Context, botID, userID int64, offset, limit int) (domain.BotAPIUserProfilePhotos, error) {
	if r == nil || botID == 0 {
		return domain.BotAPIUserProfilePhotos{}, errors.New("BOT_INVALID")
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return domain.BotAPIUserProfilePhotos{}, err
	}
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	if r.deps.Files == nil || user.Deleted {
		return domain.BotAPIUserProfilePhotos{}, nil
	}
	if userID != botID {
		visibility, err := r.userFullPrivacyVisibility(ctx, botID, userID)
		if err != nil {
			return domain.BotAPIUserProfilePhotos{}, err
		}
		if !visibility[domain.PrivacyKeyProfilePhoto] {
			return domain.BotAPIUserProfilePhotos{}, nil
		}
	}
	photos, total, err := r.deps.Files.GetProfilePhotos(ctx, domain.PeerTypeUser, userID, offset, limit, 0)
	if err != nil {
		return domain.BotAPIUserProfilePhotos{}, err
	}
	if total < offset+len(photos) {
		total = offset + len(photos)
	}
	return domain.BotAPIUserProfilePhotos{TotalCount: total, Photos: photos}, nil
}

// BotAPIGetUserChatBoosts implements getUserChatBoosts: the boosts a user
// gave a supergroup or channel. The bot must administer the chat.
func (r *Router) BotAPIGetUserChatBoosts(ctx context.Context, botID, chatID, userID int64) ([]domain.BotAPIChatBoost, error) {
	if r == nil || botID == 0 {
		return nil, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok || peer.Type != domain.PeerTypeChannel {
		return nil, errors.New("CHAT_ID_INVALID")
	}
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, true)
	if err != nil {
		return nil, err
	}
	if !botAPIChannelIsAdmin(view) {
		return nil, errors.New("CHAT_ADMIN_REQUIRED")
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return nil, err
	}
	list, err := r.deps.Channels.GetPremiumUserBoosts(ctx, botID, peer.ID, userID, int(r.clock.Now().Unix()))
	if err != nil {
		return nil, botAPIRPCErr(premiumBoostErr(err))
	}
	out := make([]domain.BotAPIChatBoost, 0, len(list.Boosts))
	for _, slot := range list.Boosts {
		boost := domain.BotAPIChatBoost{
			BoostID:        botAPIBoostID(slot),
			AddDate:        slot.Date,
			ExpirationDate: slot.Expires,
			Source:         "premium",
		}
		booster := user
		switch {
		case slot.Giveaway:
			boost.Source = "giveaway"
			boost.GiveawayMessageID = slot.GiveawayMsgID
			boost.PrizeStarCount = slot.Stars
			boost.IsUnclaimed = slot.Unclaimed
			if !slot.Unclaimed {
				boost.User = &booster
			}
		case slot.Gift:
			boost.Source = "gift_code"
			boost.User = &booster
		default:
			boost.User = &booster
		}
		out = append(out, boost)
	}
	return out, nil
}
