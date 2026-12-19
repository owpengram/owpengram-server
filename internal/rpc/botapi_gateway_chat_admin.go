package rpc

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Bot API chat administration (wave2-chat): ban/unban/restrict/promote,
// custom titles, default permissions, pins, leaving, title/description/photo.
//
// Every write goes through the same MTProto handler a human admin's client
// calls (channels.editBanned, channels.editAdmin, messages.updatePinnedMessage,
// ...), with the bot as the current user, so the stores check the rights,
// service messages are posted and members' clients get the same updates.

// botAPIBoostID is the boost id the MTProto premium.getUserBoosts answers.
func botAPIBoostID(slot domain.PremiumBoostSlot) string {
	return fmt.Sprintf("%d:%d:%d", slot.UserID, slot.Slot, slot.Date)
}

// botAPIRestrictionUntil applies the Bot API rule for until_date: a date
// less than 30 seconds or more than 366 days from now means "forever" (0).
func (r *Router) botAPIRestrictionUntil(untilDate int) int {
	if untilDate <= 0 {
		return 0
	}
	now := r.clock.Now().Unix()
	delta := int64(untilDate) - now
	if delta < 30 || delta > 366*24*int64(time.Hour/time.Second) {
		return 0
	}
	return untilDate
}

// botAPIAdminContext is the context the MTProto handlers run in for a bot.
func botAPIAdminContext(ctx context.Context, botID int64) context.Context {
	return WithUserID(ctx, botID)
}

func botAPIInputChannel(channelID int64) *tg.InputChannel {
	return &tg.InputChannel{ChannelID: channelID}
}

func botAPIInputPeerChannel(channelID int64) *tg.InputPeerChannel {
	return &tg.InputPeerChannel{ChannelID: channelID}
}

// botAPIBanRights is what Telegram clients send to remove a member: every
// right banned, view_messages included.
func botAPIBanRights(untilDate int) tg.ChatBannedRights {
	return tg.ChatBannedRights{
		ViewMessages: true, SendMessages: true, SendMedia: true, SendStickers: true,
		SendGifs: true, SendGames: true, SendInline: true, EmbedLinks: true,
		SendPolls: true, ChangeInfo: true, InviteUsers: true, PinMessages: true,
		ManageTopics: true, SendPhotos: true, SendVideos: true, SendRoundvideos: true,
		SendAudios: true, SendVoices: true, SendDocs: true, SendPlain: true,
		UntilDate: untilDate,
	}
}

// botAPIChatTarget is a member-changing call's chat and user, loaded and
// checked: a supergroup or channel the bot is in and an existing user.
type botAPIChatTarget struct {
	view   domain.ChannelView
	user   domain.User
	member domain.ChannelMember
	// found reports whether the user has a membership row (member is valid).
	found bool
}

func (r *Router) botAPILoadChatTarget(ctx context.Context, botID, chatID, userID int64, privateErr string) (botAPIChatTarget, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return botAPIChatTarget{}, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return botAPIChatTarget{}, err
		}
		return botAPIChatTarget{}, errors.New(privateErr)
	}
	view, err := r.botAPIChatChannel(ctx, botID, peer.ID, true)
	if err != nil {
		return botAPIChatTarget{}, err
	}
	user, err := r.botAPIChatUser(ctx, botID, userID)
	if err != nil {
		return botAPIChatTarget{}, err
	}
	target := botAPIChatTarget{view: view, user: user}
	if userID == botID {
		target.member, target.found = view.Self, true
		return target, nil
	}
	member, err := r.deps.Channels.GetParticipant(ctx, botID, peer.ID, userID)
	switch {
	case err == nil:
		target.member, target.found = member, true
	case errors.Is(err, domain.ErrUserNotParticipant):
	default:
		if mapped, ok := r.botAPIChannelAccessErr(ctx, peer.ID, err); ok {
			return botAPIChatTarget{}, mapped
		}
		return botAPIChatTarget{}, err
	}
	return target, nil
}

// botAPICheckRestrictable refuses to restrict the owner or an administrator
// the bot may not demote (Telegram: "can't remove chat owner", "user is an
// administrator of the chat").
func botAPICheckRestrictable(target botAPIChatTarget, botID int64) error {
	if !target.found || target.member.Status != domain.ChannelMemberActive {
		return nil
	}
	switch target.member.Role {
	case domain.ChannelRoleCreator:
		return errors.New(botAPIErrCantRemoveOwner)
	case domain.ChannelRoleAdmin:
		if !botAPICanEditAdmin(target.view, botID, target.member) {
			return errors.New(botAPIErrUserAdminInvalid)
		}
	}
	return nil
}

func (r *Router) botAPIEditBanned(ctx context.Context, botID, channelID, userID int64, rights tg.ChatBannedRights) error {
	_, err := r.onChannelsEditBanned(botAPIAdminContext(ctx, botID), &tg.ChannelsEditBannedRequest{
		Channel:      botAPIInputChannel(channelID),
		Participant:  &tg.InputPeerUser{UserID: userID},
		BannedRights: rights,
	})
	return botAPIRPCErr(err)
}

// BotAPIBanChatMember implements banChatMember. In supergroups and channels
// Telegram always removes the user's access to the history, so
// revoke_messages changes nothing here (wave3-small, checked against TDLib's
// DialogParticipantManager::ban_dialog_participant: only basic groups pass
// it on, as messages.deleteChatUser revoke_history; the channel branch is a
// plain channels.editBanned and deletes none of the user's messages).
func (r *Router) BotAPIBanChatMember(ctx context.Context, botID, chatID, userID int64, untilDate int, revokeMessages bool) (bool, error) {
	_ = revokeMessages
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	target, err := r.botAPILoadChatTarget(ctx, botID, chatID, userID, botAPIErrPrivateMemberStatus)
	if err != nil {
		return false, err
	}
	if userID == botID {
		return false, errors.New(botAPIErrCantRestrictSelf)
	}
	if err := botAPICheckRestrictable(target, botID); err != nil {
		return false, err
	}
	if err := r.botAPIEditBanned(ctx, botID, target.view.Channel.ID, userID, botAPIBanRights(r.botAPIRestrictionUntil(untilDate))); err != nil {
		return false, err
	}
	return true, nil
}

// BotAPIUnbanChatMember implements unbanChatMember. Afterwards the user is
// not a member but may join again; a current member is removed, unless
// only_if_banned asks to touch banned users only.
func (r *Router) BotAPIUnbanChatMember(ctx context.Context, botID, chatID, userID int64, onlyIfBanned bool) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	target, err := r.botAPILoadChatTarget(ctx, botID, chatID, userID, botAPIErrOnlySupergroupChannel)
	if err != nil {
		return false, err
	}
	member := target.member
	kicked := target.found && (member.Status == domain.ChannelMemberKicked || member.BannedRights.ViewMessages)
	if onlyIfBanned && !kicked {
		return true, nil
	}
	if userID == botID {
		return false, errors.New(botAPIErrCantRestrictSelf)
	}
	if !target.found || (member.Status == domain.ChannelMemberLeft && member.BannedRights == (domain.ChannelBannedRights{})) {
		return true, nil
	}
	if err := botAPICheckRestrictable(target, botID); err != nil {
		return false, err
	}
	channelID := target.view.Channel.ID
	if member.Status == domain.ChannelMemberActive {
		// Removing a member is a ban lifted at once, as Telegram does it.
		if err := r.botAPIEditBanned(ctx, botID, channelID, userID, botAPIBanRights(0)); err != nil {
			return false, err
		}
	}
	if err := r.botAPIEditBanned(ctx, botID, channelID, userID, tg.ChatBannedRights{}); err != nil {
		return false, err
	}
	return true, nil
}

// BotAPIRestrictChatMember implements restrictChatMember (supergroups only).
// rights are the forbidden actions; rights.UntilDate is the end.
func (r *Router) BotAPIRestrictChatMember(ctx context.Context, botID, chatID, userID int64, rights domain.ChannelBannedRights) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	target, err := r.botAPILoadChatTarget(ctx, botID, chatID, userID, botAPIErrOnlySupergroups)
	if err != nil {
		return false, err
	}
	if target.view.Channel.Broadcast && !target.view.Channel.Megagroup {
		return false, errors.New(botAPIErrOnlySupergroups)
	}
	if userID == botID {
		return false, errors.New(botAPIErrCantRestrictSelf)
	}
	if err := botAPICheckRestrictable(target, botID); err != nil {
		return false, err
	}
	rights.ViewMessages = false
	rights.UntilDate = r.botAPIRestrictionUntil(rights.UntilDate)
	if rights == (domain.ChannelBannedRights{UntilDate: rights.UntilDate}) {
		rights.UntilDate = 0
	}
	if err := r.botAPIEditBanned(ctx, botID, target.view.Channel.ID, userID, tgChatBannedRights(rights)); err != nil {
		return false, err
	}
	return true, nil
}

// BotAPIPromoteChatMember implements promoteChatMember. No rights demotes
// the administrator to a plain member. In channels, any promotion without
// an explicit can_restrict_members grants it (Client.cpp).
func (r *Router) BotAPIPromoteChatMember(ctx context.Context, botID, chatID, userID int64, rights domain.ChannelAdminRights, canRestrictMembersSet bool) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	target, err := r.botAPILoadChatTarget(ctx, botID, chatID, userID, botAPIErrOnlySupergroupChannel)
	if err != nil {
		return false, err
	}
	if userID == botID {
		return false, errors.New(botAPIErrCantPromoteSelf)
	}
	promotion := rights != (domain.ChannelAdminRights{})
	broadcast := target.view.Channel.Broadcast && !target.view.Channel.Megagroup
	if promotion && broadcast && !canRestrictMembersSet {
		rights.BanUsers = true
	}
	if promotion {
		// Any administrator right includes managing the chat (TDLib's
		// can_manage_chat, MTProto "other").
		rights.ManageChat = true
	}
	if target.found && target.member.Role == domain.ChannelRoleCreator && target.member.Status == domain.ChannelMemberActive {
		return false, errors.New("USER_CREATOR")
	}
	isAdmin := target.found && target.member.Role == domain.ChannelRoleAdmin && target.member.Status == domain.ChannelMemberActive
	if !promotion && !isAdmin {
		return true, nil
	}
	req := &tg.ChannelsEditAdminRequest{
		Channel:     botAPIInputChannel(target.view.Channel.ID),
		UserID:      &tg.InputUser{UserID: userID},
		AdminRights: tgChatAdminRights(rights),
	}
	if !promotion {
		// Empty rights demote; tgChatAdminRights would still set "other".
		req.AdminRights = tg.ChatAdminRights{}
	}
	if _, err := r.onChannelsEditAdmin(botAPIAdminContext(ctx, botID), req); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// botAPIMaxCustomTitleLength is Telegram's admin rank limit.
const botAPIMaxCustomTitleLength = 16

// BotAPISetChatAdministratorCustomTitle implements
// setChatAdministratorCustomTitle for an administrator the bot promoted.
func (r *Router) BotAPISetChatAdministratorCustomTitle(ctx context.Context, botID, chatID, userID int64, customTitle string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	target, err := r.botAPILoadChatTarget(ctx, botID, chatID, userID, botAPIErrOnlySupergroups)
	if err != nil {
		return false, err
	}
	if target.view.Channel.Broadcast && !target.view.Channel.Megagroup {
		return false, errors.New(botAPIErrOnlySupergroups)
	}
	if utf8.RuneCountInString(customTitle) > botAPIMaxCustomTitleLength {
		return false, errors.New("ADMIN_RANK_INVALID")
	}
	member := target.member
	active := target.found && member.Status == domain.ChannelMemberActive
	switch {
	case active && member.Role == domain.ChannelRoleCreator:
		return false, errors.New(botAPIErrOwnerCustomTitle)
	case !active || member.Role != domain.ChannelRoleAdmin:
		return false, errors.New(botAPIErrNotAdministrator)
	case !botAPICanEditAdmin(target.view, botID, member):
		return false, errors.New(botAPIErrCustomTitleRights)
	}
	req := &tg.ChannelsEditAdminRequest{
		Channel:     botAPIInputChannel(target.view.Channel.ID),
		UserID:      &tg.InputUser{UserID: userID},
		AdminRights: tgChatAdminRights(member.AdminRights),
	}
	req.SetRank(customTitle)
	if _, err := r.onChannelsEditAdmin(botAPIAdminContext(ctx, botID), req); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPISetChatPermissions implements setChatPermissions: the default
// permissions of a supergroup. rights are the forbidden actions.
func (r *Router) BotAPISetChatPermissions(ctx context.Context, botID, chatID int64, rights domain.ChannelBannedRights) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivatePermissions)
	if err != nil {
		return false, err
	}
	if view.Channel.Broadcast && !view.Channel.Megagroup {
		return false, errors.New(botAPIErrOnlySupergroups)
	}
	rights.ViewMessages = false
	rights.UntilDate = 0
	_, err = r.onMessagesEditChatDefaultBannedRights(botAPIAdminContext(ctx, botID), &tg.MessagesEditChatDefaultBannedRightsRequest{
		Peer:         botAPIInputPeerChannel(view.Channel.ID),
		BannedRights: tgChatBannedRights(rights),
	})
	return botAPINotModifiedOK(err)
}

// botAPINotModifiedOK treats CHAT_NOT_MODIFIED as success: TDLib answers ok
// when the requested state is already in place.
func botAPINotModifiedOK(err error) (bool, error) {
	err = botAPIRPCErr(err)
	if err != nil && err.Error() != "CHAT_NOT_MODIFIED" {
		return false, err
	}
	return true, nil
}

// botAPIAdminChannel loads the supergroup or channel of a chat-wide admin
// method; a private chat answers privateErr.
func (r *Router) botAPIAdminChannel(ctx context.Context, botID, chatID int64, privateErr string) (domain.ChannelView, error) {
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return domain.ChannelView{}, errors.New("CHAT_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return domain.ChannelView{}, err
		}
		return domain.ChannelView{}, errors.New(privateErr)
	}
	return r.botAPIChatChannel(ctx, botID, peer.ID, true)
}

// BotAPIBanChatSenderChat / BotAPIUnbanChatSenderChat: this server keeps no
// per-chat bans of sender chats (channels posting into a supergroup), so
// after the usual chat checks the methods answer that they are unsupported.
func (r *Router) BotAPIBanChatSenderChat(ctx context.Context, botID, chatID, senderChatID int64, untilDate int) (bool, error) {
	return r.botAPISenderChatBan(ctx, botID, chatID, senderChatID)
}

func (r *Router) BotAPIUnbanChatSenderChat(ctx context.Context, botID, chatID, senderChatID int64) (bool, error) {
	return r.botAPISenderChatBan(ctx, botID, chatID, senderChatID)
}

func (r *Router) botAPISenderChatBan(ctx context.Context, botID, chatID, senderChatID int64) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	if _, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivateMemberStatus); err != nil {
		return false, err
	}
	sender, ok := botAPIPeerFromChatID(senderChatID)
	if !ok || sender.Type != domain.PeerTypeChannel {
		return false, errors.New("PARTICIPANT_ID_INVALID")
	}
	return false, errors.New(botAPIErrSenderChatUnsupported)
}

// BotAPIPinChatMessage implements pinChatMessage in private chats,
// supergroups and channels.
func (r *Router) BotAPIPinChatMessage(ctx context.Context, botID, chatID int64, messageID int, silent bool) (bool, error) {
	return r.botAPIUpdatePinned(ctx, botID, chatID, messageID, true, silent)
}

// BotAPIUnpinChatMessage implements unpinChatMessage; message_id 0 unpins
// the most recently pinned message.
func (r *Router) BotAPIUnpinChatMessage(ctx context.Context, botID, chatID int64, messageID int) (bool, error) {
	return r.botAPIUpdatePinned(ctx, botID, chatID, messageID, false, false)
}

func (r *Router) botAPIUpdatePinned(ctx context.Context, botID, chatID int64, messageID int, pin, silent bool) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	var input tg.InputPeerClass
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return false, err
		}
		if !pin && messageID == 0 {
			messageID = r.botAPILatestPrivatePinned(ctx, botID, peer)
		}
		input = &tg.InputPeerUser{UserID: peer.ID}
	} else {
		view, err := r.botAPIChatChannel(ctx, botID, peer.ID, true)
		if err != nil {
			return false, err
		}
		if !pin && messageID == 0 {
			messageID = view.Channel.PinnedMessageID
		}
		input = botAPIInputPeerChannel(peer.ID)
	}
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		return false, errors.New("MESSAGE_ID_INVALID")
	}
	if peer.Type == domain.PeerTypeUser {
		if err := r.botAPICheckPrivateMessage(ctx, botID, peer, messageID); err != nil {
			return false, err
		}
	}
	req := &tg.MessagesUpdatePinnedMessageRequest{Peer: input, ID: messageID}
	req.SetSilent(silent)
	req.SetUnpin(!pin)
	_, err := r.onMessagesUpdatePinnedMessage(botAPIAdminContext(ctx, botID), req)
	return botAPINotModifiedOK(err)
}

// botAPICheckPrivateMessage makes sure a private message id belongs to that
// chat: ids are per account box, so an id of another chat must not be pinned.
func (r *Router) botAPICheckPrivateMessage(ctx context.Context, botID int64, peer domain.Peer, messageID int) error {
	if r.deps.Messages == nil {
		return errors.New("MESSAGE_ID_INVALID")
	}
	list, err := r.deps.Messages.GetMessages(ctx, botID, []int{messageID})
	if err != nil {
		return err
	}
	for _, msg := range list.Messages {
		if msg.ID == messageID && msg.Peer == peer {
			return nil
		}
	}
	return errors.New("MESSAGE_ID_INVALID")
}

func (r *Router) botAPILatestPrivatePinned(ctx context.Context, botID int64, peer domain.Peer) int {
	if r.deps.Messages == nil {
		return 0
	}
	list, err := r.deps.Messages.GetHistory(ctx, botID, domain.MessageFilter{HasPeer: true, Peer: peer, PinnedOnly: true, Limit: 1})
	if err != nil {
		return 0
	}
	for _, msg := range list.Messages {
		if msg.Pinned && msg.Peer == peer {
			return msg.ID
		}
	}
	return 0
}

// BotAPIUnpinAllChatMessages implements unpinAllChatMessages.
func (r *Router) BotAPIUnpinAllChatMessages(ctx context.Context, botID, chatID int64) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	peer, ok := botAPIPeerFromChatID(chatID)
	if !ok {
		return false, errors.New("CHAT_ID_INVALID")
	}
	var input tg.InputPeerClass
	if peer.Type == domain.PeerTypeUser {
		if _, err := r.botAPIPrivateChatUser(ctx, botID, peer.ID); err != nil {
			return false, err
		}
		input = &tg.InputPeerUser{UserID: peer.ID}
	} else {
		if _, err := r.botAPIChatChannel(ctx, botID, peer.ID, true); err != nil {
			return false, err
		}
		input = botAPIInputPeerChannel(peer.ID)
	}
	_, err := r.onMessagesUnpinAllMessages(botAPIAdminContext(ctx, botID), &tg.MessagesUnpinAllMessagesRequest{Peer: input})
	return botAPINotModifiedOK(err)
}

// BotAPILeaveChat implements leaveChat.
func (r *Router) BotAPILeaveChat(ctx context.Context, botID, chatID int64) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivateMemberStatus)
	if err != nil {
		return false, err
	}
	if _, err := r.onChannelsLeaveChannel(botAPIAdminContext(ctx, botID), botAPIInputChannel(view.Channel.ID)); err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPISetChatTitle implements setChatTitle (1-128 characters).
func (r *Router) BotAPISetChatTitle(ctx context.Context, botID, chatID int64, title string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivateTitle)
	if err != nil {
		return false, err
	}
	if view.Channel.Title == title {
		return true, nil
	}
	_, err = r.onChannelsEditTitle(botAPIAdminContext(ctx, botID), &tg.ChannelsEditTitleRequest{
		Channel: botAPIInputChannel(view.Channel.ID),
		Title:   title,
	})
	return botAPINotModifiedOK(err)
}

// BotAPISetChatDescription implements setChatDescription (0-255 characters).
func (r *Router) BotAPISetChatDescription(ctx context.Context, botID, chatID int64, description string) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivateDescription)
	if err != nil {
		return false, err
	}
	if utf8.RuneCountInString(description) > maxChannelAboutLength {
		return false, errors.New("CHAT_ABOUT_TOO_LONG")
	}
	if view.Channel.About == description {
		return false, errors.New("CHAT_ABOUT_NOT_MODIFIED")
	}
	_, err = r.onMessagesEditChatAbout(botAPIAdminContext(ctx, botID), &tg.MessagesEditChatAboutRequest{
		Peer:  botAPIInputPeerChannel(view.Channel.ID),
		About: description,
	})
	if err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPISetChatPhoto implements setChatPhoto from an uploaded image.
func (r *Router) BotAPISetChatPhoto(ctx context.Context, botID, chatID int64, fileBytes []byte) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivatePhoto)
	if err != nil {
		return false, err
	}
	if r.deps.Files == nil || len(fileBytes) == 0 {
		return false, errors.New("PHOTO_INVALID")
	}
	// Check the right before storing an image nobody may use.
	if _, err := r.deps.Channels.GetChannelForChangeInfo(ctx, botID, view.Channel.ID); err != nil {
		return false, botAPIRPCErr(channelAdminErr(err))
	}
	photo, err := r.deps.Files.CreatePhotoFromBytes(domain.WithContentUploader(ctx, botID), fileBytes)
	if err != nil {
		return false, botAPIMediaErr(err)
	}
	_, err = r.onChannelsEditPhoto(botAPIAdminContext(ctx, botID), &tg.ChannelsEditPhotoRequest{
		Channel: botAPIInputChannel(view.Channel.ID),
		Photo:   &tg.InputChatPhoto{ID: &tg.InputPhoto{ID: photo.ID, AccessHash: photo.AccessHash}},
	})
	if err != nil {
		return false, botAPIRPCErr(err)
	}
	return true, nil
}

// BotAPIDeleteChatPhoto implements deleteChatPhoto.
func (r *Router) BotAPIDeleteChatPhoto(ctx context.Context, botID, chatID int64) (bool, error) {
	if r == nil || botID == 0 {
		return false, errors.New("BOT_INVALID")
	}
	view, err := r.botAPIAdminChannel(ctx, botID, chatID, botAPIErrPrivatePhoto)
	if err != nil {
		return false, err
	}
	_, err = r.onChannelsEditPhoto(botAPIAdminContext(ctx, botID), &tg.ChannelsEditPhotoRequest{
		Channel: botAPIInputChannel(view.Channel.ID),
		Photo:   &tg.InputChatPhotoEmpty{},
	})
	return botAPINotModifiedOK(err)
}
