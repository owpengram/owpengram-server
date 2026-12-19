package rpc

import (
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
)

// wave2-chat: chat information and administration through the Bot API
// gateway, on the in-memory stores.

func (f botAPIReceiveFixture) chatID() int64 {
	return -botAPIChannelChatIDBase - f.channel.ID
}

func (f botAPIReceiveFixture) promoteBot(t *testing.T, rights domain.ChannelAdminRights) {
	t.Helper()
	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, MemberID: f.bot.ID, AdminRights: rights, Date: int(time.Now().Unix()),
	}); err != nil {
		t.Fatalf("promote bot: %v", err)
	}
}

func (f botAPIReceiveFixture) addMember(t *testing.T, phone string) domain.User {
	t.Helper()
	user := f.createUser(t, phone)
	if _, err := f.channels.InviteToChannel(f.ctx, f.owner.ID, f.channel.ID, []int64{user.ID}, int(time.Now().Unix())); err != nil {
		t.Fatalf("invite member: %v", err)
	}
	return user
}

func (f botAPIReceiveFixture) member(t *testing.T, userID int64) domain.ChannelMember {
	t.Helper()
	member, err := f.channels.GetParticipant(f.ctx, f.owner.ID, f.channel.ID, userID)
	if err != nil {
		t.Fatalf("GetParticipant(%d): %v", userID, err)
	}
	return member
}

func allBotAdminRights() domain.ChannelAdminRights {
	return domain.ChannelAdminRights{
		ChangeInfo: true, DeleteMessages: true, BanUsers: true, InviteUsers: true,
		PinMessages: true, AddAdmins: true, ManageCall: true, ManageChat: true, ManageTopics: true,
	}
}

// getChatMember answers for any user id, also users who never met the bot
// (subscription-check bots), with Telegram's statuses.
func TestBotAPIGetChatMemberStatuses(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	stranger := f.createUser(t, "15550009001")

	got, err := f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), f.owner.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberCreator || got.User.ID != f.owner.ID {
		t.Fatalf("owner = %+v, %v; want creator", got, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), f.bot.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberMember {
		t.Fatalf("bot itself = %+v, %v; want member", got, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), stranger.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberLeft || got.User.ID != stranger.ID {
		t.Fatalf("stranger = %+v, %v; want left", got, err)
	}
	_, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), 987654321)
	wantBotAPIErr(t, "unknown user", err, "USER_NOT_FOUND")

	member := f.addMember(t, "15550009002")
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberMember {
		t.Fatalf("member = %+v, %v; want member", got, err)
	}
	if _, err := f.channels.EditBanned(f.ctx, f.owner.ID, domain.EditChannelBannedRequest{
		UserID: f.owner.ID, ChannelID: f.channel.ID, Participant: domain.Peer{Type: domain.PeerTypeUser, ID: member.ID},
		BannedRights: domain.ChannelBannedRights{ViewMessages: true}, Date: int(time.Now().Unix()),
	}); err != nil {
		t.Fatalf("owner bans: %v", err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberKicked {
		t.Fatalf("banned = %+v, %v; want kicked", got, err)
	}

	// A chat the bot is not in is not readable.
	if _, err := f.channels.LeaveChannel(f.ctx, f.bot.ID, f.channel.ID, int(time.Now().Unix())); err != nil {
		t.Fatalf("bot leaves: %v", err)
	}
	_, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), f.owner.ID)
	wantBotAPIErr(t, "after leaving", err, "CHAT_ID_INVALID")
}

func TestBotAPIGetChatAdministratorsAndCount(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	f.addMember(t, "15550009011")
	admins, err := f.router.BotAPIGetChatAdministrators(f.ctx, f.bot.ID, f.chatID())
	if err != nil || len(admins) != 1 || admins[0].Status != domain.BotAPIChatMemberCreator {
		t.Fatalf("admins = %+v, %v; want the creator only", admins, err)
	}
	f.promoteBot(t, allBotAdminRights())
	admins, err = f.router.BotAPIGetChatAdministrators(f.ctx, f.bot.ID, f.chatID())
	if err != nil || len(admins) != 2 {
		t.Fatalf("admins after promotion = %+v, %v; want creator + bot", admins, err)
	}
	count, err := f.router.BotAPIGetChatMemberCount(f.ctx, f.bot.ID, f.chatID())
	if err != nil || count != 3 {
		t.Fatalf("member count = %d, %v; want 3", count, err)
	}
	_, err = f.router.BotAPIGetChatAdministrators(f.ctx, f.bot.ID, f.owner.ID)
	wantBotAPIErr(t, "private admins", err, botAPIErrNoPrivateAdmins)
	if count, err := f.router.BotAPIGetChatMemberCount(f.ctx, f.bot.ID, f.owner.ID); err != nil || count != 2 {
		t.Fatalf("private count = %d, %v; want 2", count, err)
	}
}

func TestBotAPIBanUnbanRestrictNeedRights(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	member := f.addMember(t, "15550009021")

	_, err := f.router.BotAPIBanChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, 0, false)
	wantBotAPIErr(t, "ban without rights", err, "CHAT_ADMIN_REQUIRED")
	if got := f.member(t, member.ID); got.Status != domain.ChannelMemberActive {
		t.Fatalf("member after refused ban = %+v", got)
	}

	f.promoteBot(t, allBotAdminRights())
	_, err = f.router.BotAPIBanChatMember(f.ctx, f.bot.ID, f.chatID(), f.owner.ID, 0, false)
	wantBotAPIErr(t, "ban owner", err, botAPIErrCantRemoveOwner)
	_, err = f.router.BotAPIBanChatMember(f.ctx, f.bot.ID, f.chatID(), f.bot.ID, 0, false)
	wantBotAPIErr(t, "ban self", err, botAPIErrCantRestrictSelf)
	_, err = f.router.BotAPIBanChatMember(f.ctx, f.bot.ID, f.owner.ID, member.ID, 0, false)
	if err == nil {
		t.Fatal("ban in a private chat succeeded")
	}

	// restrict: the member stays in the chat with fewer permissions.
	ok, err := f.router.BotAPIRestrictChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, domain.ChannelBannedRights{SendPlain: true, SendPhotos: true})
	if err != nil || !ok {
		t.Fatalf("restrict = %v, %v", ok, err)
	}
	got, err := f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberRestricted || !got.IsMember || !got.BannedRights.SendPlain {
		t.Fatalf("restricted member = %+v, %v", got, err)
	}

	until := int(time.Now().Add(time.Hour).Unix())
	if ok, err := f.router.BotAPIBanChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, until, true); err != nil || !ok {
		t.Fatalf("ban = %v, %v", ok, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberKicked || got.UntilDate != until {
		t.Fatalf("banned member = %+v, %v; want kicked until %d", got, err, until)
	}

	if ok, err := f.router.BotAPIUnbanChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, true); err != nil || !ok {
		t.Fatalf("unban = %v, %v", ok, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberLeft {
		t.Fatalf("unbanned member = %+v, %v; want left", got, err)
	}

	// only_if_banned leaves a member alone; without it unban removes them.
	other := f.addMember(t, "15550009022")
	if ok, err := f.router.BotAPIUnbanChatMember(f.ctx, f.bot.ID, f.chatID(), other.ID, true); err != nil || !ok {
		t.Fatalf("unban only_if_banned = %v, %v", ok, err)
	}
	if got := f.member(t, other.ID); got.Status != domain.ChannelMemberActive {
		t.Fatalf("member after only_if_banned = %+v, want still active", got)
	}
	if ok, err := f.router.BotAPIUnbanChatMember(f.ctx, f.bot.ID, f.chatID(), other.ID, false); err != nil || !ok {
		t.Fatalf("unban member = %v, %v", ok, err)
	}
	if got := f.member(t, other.ID); got.Status != domain.ChannelMemberLeft {
		t.Fatalf("member after unban = %+v, want left", got)
	}
}

func TestBotAPIPromoteAndCustomTitle(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	member := f.addMember(t, "15550009031")
	f.promoteBot(t, allBotAdminRights())

	ok, err := f.router.BotAPIPromoteChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, domain.ChannelAdminRights{PinMessages: true, DeleteMessages: true}, false)
	if err != nil || !ok {
		t.Fatalf("promote = %v, %v", ok, err)
	}
	got, err := f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberAdministrator || !got.AdminRights.PinMessages || !got.CanBeEdited {
		t.Fatalf("promoted = %+v, %v", got, err)
	}
	if ok, err := f.router.BotAPISetChatAdministratorCustomTitle(f.ctx, f.bot.ID, f.chatID(), member.ID, "Moderator"); err != nil || !ok {
		t.Fatalf("custom title = %v, %v", ok, err)
	}
	if got := f.member(t, member.ID); got.Rank != "Moderator" || !got.AdminRights.PinMessages {
		t.Fatalf("after custom title = %+v", got)
	}
	_, err = f.router.BotAPISetChatAdministratorCustomTitle(f.ctx, f.bot.ID, f.chatID(), f.owner.ID, "Boss")
	wantBotAPIErr(t, "owner title", err, botAPIErrOwnerCustomTitle)
	_, err = f.router.BotAPISetChatAdministratorCustomTitle(f.ctx, f.bot.ID, f.chatID(), member.ID, strings.Repeat("x", 17))
	wantBotAPIErr(t, "long title", err, "ADMIN_RANK_INVALID")
	_, err = f.router.BotAPIPromoteChatMember(f.ctx, f.bot.ID, f.chatID(), f.bot.ID, domain.ChannelAdminRights{PinMessages: true}, false)
	wantBotAPIErr(t, "promote self", err, botAPIErrCantPromoteSelf)

	// No rights demotes.
	if ok, err := f.router.BotAPIPromoteChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID, domain.ChannelAdminRights{}, false); err != nil || !ok {
		t.Fatalf("demote = %v, %v", ok, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, f.chatID(), member.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberMember {
		t.Fatalf("demoted = %+v, %v", got, err)
	}
	_, err = f.router.BotAPISetChatAdministratorCustomTitle(f.ctx, f.bot.ID, f.chatID(), member.ID, "Mod")
	wantBotAPIErr(t, "title for a member", err, botAPIErrNotAdministrator)
}

func TestBotAPIChatSettingsAndPins(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	_, err := f.router.BotAPISetChatTitle(f.ctx, f.bot.ID, f.chatID(), "Renamed")
	wantBotAPIErr(t, "title without rights", err, "CHAT_ADMIN_REQUIRED")

	f.promoteBot(t, allBotAdminRights())
	if ok, err := f.router.BotAPISetChatTitle(f.ctx, f.bot.ID, f.chatID(), "Renamed"); err != nil || !ok {
		t.Fatalf("setChatTitle = %v, %v", ok, err)
	}
	if ok, err := f.router.BotAPISetChatDescription(f.ctx, f.bot.ID, f.chatID(), "About us"); err != nil || !ok {
		t.Fatalf("setChatDescription = %v, %v", ok, err)
	}
	_, err = f.router.BotAPISetChatDescription(f.ctx, f.bot.ID, f.chatID(), "About us")
	wantBotAPIErr(t, "same description", err, "CHAT_ABOUT_NOT_MODIFIED")
	if ok, err := f.router.BotAPISetChatPermissions(f.ctx, f.bot.ID, f.chatID(), domain.ChannelBannedRights{SendPolls: true, PinMessages: true}); err != nil || !ok {
		t.Fatalf("setChatPermissions = %v, %v", ok, err)
	}
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, f.chatID())
	if err != nil || info.Channel == nil || info.Channel.Title != "Renamed" || info.Channel.About != "About us" || !info.Channel.DefaultBannedRights.SendPolls {
		t.Fatalf("getChat = %+v, %v", info.Channel, err)
	}

	sent, err := f.router.BotAPISendMessage(f.ctx, f.bot.ID, f.chatID(), "pin me", nil, nil, domain.BotAPISendOptions{})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if ok, err := f.router.BotAPIPinChatMessage(f.ctx, f.bot.ID, f.chatID(), sent.ID, true); err != nil || !ok {
		t.Fatalf("pin = %v, %v", ok, err)
	}
	info, err = f.router.BotAPIGetChat(f.ctx, f.bot.ID, f.chatID())
	if err != nil || info.PinnedMessage == nil || info.PinnedMessage.ID != sent.ID {
		t.Fatalf("pinned after pin = %+v, %v", info.PinnedMessage, err)
	}
	_, err = f.router.BotAPIPinChatMessage(f.ctx, f.bot.ID, f.chatID(), 999999, false)
	wantBotAPIErr(t, "pin missing message", err, "MESSAGE_ID_INVALID")
	if ok, err := f.router.BotAPIUnpinChatMessage(f.ctx, f.bot.ID, f.chatID(), 0); err != nil || !ok {
		t.Fatalf("unpin latest = %v, %v", ok, err)
	}
	history, err := f.channels.GetMessages(f.ctx, f.owner.ID, f.channel.ID, []int{sent.ID})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].Pinned {
		t.Fatalf("message after unpin = %+v, %v", history.Messages, err)
	}
	if ok, err := f.router.BotAPIUnpinAllChatMessages(f.ctx, f.bot.ID, f.chatID()); err != nil || !ok {
		t.Fatalf("unpinAll = %v, %v", ok, err)
	}

	stranger := f.createUser(t, "15550009042")
	_, err = f.router.BotAPISetChatTitle(f.ctx, f.bot.ID, stranger.ID, "x")
	wantBotAPIErr(t, "unknown private chat", err, "CHAT_ID_INVALID")
	_, err = f.router.BotAPISetChatTitle(f.ctx, f.bot.ID, f.owner.ID, "x")
	wantBotAPIErr(t, "private title", err, botAPIErrPrivateTitle)

	if ok, err := f.router.BotAPILeaveChat(f.ctx, f.bot.ID, f.chatID()); err != nil || !ok {
		t.Fatalf("leaveChat = %v, %v", ok, err)
	}
	if got := f.member(t, f.bot.ID); got.Status == domain.ChannelMemberActive {
		t.Fatalf("bot still a member after leaveChat: %+v", got)
	}
}

func TestBotAPIChatInviteLinks(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	_, err := f.router.BotAPIExportChatInviteLink(f.ctx, f.bot.ID, f.chatID())
	if err == nil {
		t.Fatal("a plain member exported an invite link")
	}
	f.promoteBot(t, allBotAdminRights())
	primary, err := f.router.BotAPIExportChatInviteLink(f.ctx, f.bot.ID, f.chatID())
	if err != nil || !strings.Contains(primary, "+") {
		t.Fatalf("export = %q, %v", primary, err)
	}
	link, err := f.router.BotAPICreateChatInviteLink(f.ctx, f.bot.ID, f.chatID(), domain.BotAPIChatInviteLinkInput{Name: "promo", MemberLimit: 5})
	if err != nil || link.Name != "promo" || link.MemberLimit != 5 || link.Creator.ID != f.bot.ID || link.IsPrimary || link.IsRevoked {
		t.Fatalf("create = %+v, %v", link, err)
	}
	_, err = f.router.BotAPICreateChatInviteLink(f.ctx, f.bot.ID, f.chatID(), domain.BotAPIChatInviteLinkInput{MemberLimit: 5, CreatesJoinRequest: true})
	wantBotAPIErr(t, "limit with join request", err, "BOTAPI_INVITE_LIMIT_WITH_REQUEST")
	edited, err := f.router.BotAPIEditChatInviteLink(f.ctx, f.bot.ID, f.chatID(), link.Link, domain.BotAPIChatInviteLinkInput{Name: "renamed", CreatesJoinRequest: true})
	if err != nil || edited.Name != "renamed" || !edited.CreatesJoinRequest {
		t.Fatalf("edit = %+v, %v", edited, err)
	}
	revoked, err := f.router.BotAPIRevokeChatInviteLink(f.ctx, f.bot.ID, f.chatID(), link.Link)
	if err != nil || !revoked.IsRevoked || revoked.Link != link.Link {
		t.Fatalf("revoke = %+v, %v", revoked, err)
	}
	// wave3-money: paid links exist for channels only; this chat is a supergroup.
	_, err = f.router.BotAPICreateChatSubscriptionInviteLink(f.ctx, f.bot.ID, f.chatID(), "paid", 2592000, 10)
	wantBotAPIErr(t, "subscription link", err, "BOTAPI_SUBSCRIPTION_CHANNEL_ONLY")
}

// getChat on a private chat follows the user's privacy settings and only
// works for users the bot knows.
func TestBotAPIGetPrivateChat(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	stranger := f.createUser(t, "15550009041")
	_, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, stranger.ID)
	wantBotAPIErr(t, "stranger", err, "CHAT_ID_INVALID")
	botAPITestStartBot(t, f.router, stranger.ID, f.bot.ID)
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, stranger.ID)
	if err != nil || info.User == nil || info.User.ID != stranger.ID {
		t.Fatalf("private getChat = %+v, %v", info, err)
	}
	// The owner shares the group with the bot, so the bot knows them.
	if _, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, f.owner.ID); err != nil {
		t.Fatalf("getChat of a group member: %v", err)
	}
	photos, err := f.router.BotAPIGetUserProfilePhotos(f.ctx, f.bot.ID, stranger.ID, 0, 10)
	if err != nil || photos.TotalCount != 0 {
		t.Fatalf("profile photos = %+v, %v", photos, err)
	}
	_, err = f.router.BotAPIGetUserProfilePhotos(f.ctx, f.bot.ID, 987654321, 0, 10)
	wantBotAPIErr(t, "photos of unknown user", err, "USER_NOT_FOUND")
}

func TestBotAPIJoinRequests(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	f.promoteBot(t, allBotAdminRights())
	stranger := f.createUser(t, "15550009051")
	_, err := f.router.BotAPIProcessChatJoinRequest(f.ctx, f.bot.ID, f.chatID(), stranger.ID, true)
	wantBotAPIErr(t, "approve without request", err, "HIDE_REQUESTER_MISSING")
	_, err = f.router.BotAPIBanChatSenderChat(f.ctx, f.bot.ID, f.chatID(), -1000000000123, 0)
	wantBotAPIErr(t, "ban unknown sender chat", err, "PARTICIPANT_ID_INVALID")
}

// The subscription-check case: a bot administering a broadcast channel asks
// about users who never talked to it.
func TestBotAPIGetChatMemberInBroadcastChannel(t *testing.T) {
	f := newBotAPIReceiveFixture(t, false)
	created, err := f.channels.CreateChannel(f.ctx, f.owner.ID, domain.CreateChannelRequest{
		CreatorUserID: f.owner.ID, Title: "News", Broadcast: true, RandomID: 4242, Date: int(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	chatID := -botAPIChannelChatIDBase - created.Channel.ID
	subscriber := f.createUser(t, "15550009061")
	outsider := f.createUser(t, "15550009062")
	if _, err := f.channels.InviteToChannel(f.ctx, f.owner.ID, created.Channel.ID, []int64{subscriber.ID}, int(time.Now().Unix())); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	// Not in the channel yet: chat not found (the channel is private).
	_, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, chatID, subscriber.ID)
	wantBotAPIErr(t, "outside the channel", err, "CHAT_ID_INVALID")

	if _, err := f.channels.EditAdmin(f.ctx, f.owner.ID, domain.EditChannelAdminRequest{
		UserID: f.owner.ID, ChannelID: created.Channel.ID, MemberID: f.bot.ID,
		AdminRights: domain.ChannelAdminRights{PostMessages: true, ManageChat: true}, Date: int(time.Now().Unix()),
	}); err != nil {
		t.Fatalf("make bot admin: %v", err)
	}
	got, err := f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, chatID, subscriber.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberMember || !got.Broadcast {
		t.Fatalf("subscriber = %+v, %v; want member", got, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, chatID, outsider.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberLeft {
		t.Fatalf("outsider = %+v, %v; want left", got, err)
	}
	got, err = f.router.BotAPIGetChatMember(f.ctx, f.bot.ID, chatID, f.bot.ID)
	if err != nil || got.Status != domain.BotAPIChatMemberAdministrator || !got.AdminRights.PostMessages {
		t.Fatalf("bot = %+v, %v; want administrator", got, err)
	}
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, chatID)
	if err != nil || info.Channel == nil || !info.Channel.Broadcast {
		t.Fatalf("getChat channel = %+v, %v", info, err)
	}
	_, err = f.router.BotAPIRestrictChatMember(f.ctx, f.bot.ID, chatID, subscriber.ID, domain.ChannelBannedRights{SendPlain: true})
	wantBotAPIErr(t, "restrict in a channel", err, botAPIErrOnlySupergroups)
}
