package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"telesrv/internal/domain"
)

// fakeChatGateway records the chat method calls (wave2-chat).
type fakeChatGateway struct {
	*fakeBotAPIGateway
	calls       []string
	chatID      int64
	userID      int64
	banned      domain.ChannelBannedRights
	admin       domain.ChannelAdminRights
	restrictSet bool
	untilDate   int
	onlyBanned  bool
	silent      bool
	messageID   int
	title       string
	photo       []byte
	invite      domain.BotAPIChatInviteLinkInput
	member      domain.BotAPIChatMember
	err         error
}

func (f *fakeChatGateway) call(name string, chatID, userID int64) error {
	f.calls = append(f.calls, name)
	f.chatID, f.userID = chatID, userID
	return f.err
}

func (f *fakeChatGateway) BotAPIGetChat(_ context.Context, _ int64, chatID int64) (domain.BotAPIChatFullInfo, error) {
	err := f.call("getChat", chatID, 0)
	if chatID > 0 {
		return domain.BotAPIChatFullInfo{Peer: domain.Peer{Type: domain.PeerTypeUser, ID: chatID}, User: &domain.User{ID: chatID, FirstName: "Ann", Username: "ann"}, Bio: "hi", MaxReactionCount: 11}, err
	}
	channel := domain.Channel{ID: 77, Title: "Group", Megagroup: true, About: "desc", SlowmodeSeconds: 10,
		DefaultBannedRights: domain.ChannelBannedRights{SendPolls: true}}
	return domain.BotAPIChatFullInfo{Peer: domain.Peer{Type: domain.PeerTypeChannel, ID: 77}, Channel: &channel, InviteLink: "https://t.me/+abc", MaxReactionCount: 11}, err
}

func (f *fakeChatGateway) BotAPIGetChatMember(_ context.Context, _ int64, chatID, userID int64) (domain.BotAPIChatMember, error) {
	return f.member, f.call("getChatMember", chatID, userID)
}

func (f *fakeChatGateway) BotAPIGetChatAdministrators(_ context.Context, _ int64, chatID int64) ([]domain.BotAPIChatMember, error) {
	return []domain.BotAPIChatMember{{User: domain.User{ID: 5, FirstName: "Own"}, Status: domain.BotAPIChatMemberCreator}}, f.call("getChatAdministrators", chatID, 0)
}

func (f *fakeChatGateway) BotAPIGetChatMemberCount(_ context.Context, _ int64, chatID int64) (int, error) {
	return 42, f.call("getChatMemberCount", chatID, 0)
}

func (f *fakeChatGateway) BotAPIBanChatMember(_ context.Context, _ int64, chatID, userID int64, untilDate int, _ bool) (bool, error) {
	f.untilDate = untilDate
	return true, f.call("ban", chatID, userID)
}

func (f *fakeChatGateway) BotAPIUnbanChatMember(_ context.Context, _ int64, chatID, userID int64, onlyIfBanned bool) (bool, error) {
	f.onlyBanned = onlyIfBanned
	return true, f.call("unban", chatID, userID)
}

func (f *fakeChatGateway) BotAPIRestrictChatMember(_ context.Context, _ int64, chatID, userID int64, rights domain.ChannelBannedRights) (bool, error) {
	f.banned = rights
	return true, f.call("restrict", chatID, userID)
}

func (f *fakeChatGateway) BotAPIPromoteChatMember(_ context.Context, _ int64, chatID, userID int64, rights domain.ChannelAdminRights, restrictSet bool) (bool, error) {
	f.admin, f.restrictSet = rights, restrictSet
	return true, f.call("promote", chatID, userID)
}

func (f *fakeChatGateway) BotAPISetChatAdministratorCustomTitle(_ context.Context, _ int64, chatID, userID int64, title string) (bool, error) {
	f.title = title
	return true, f.call("customTitle", chatID, userID)
}

func (f *fakeChatGateway) BotAPISetChatPermissions(_ context.Context, _ int64, chatID int64, rights domain.ChannelBannedRights) (bool, error) {
	f.banned = rights
	return true, f.call("permissions", chatID, 0)
}

func (f *fakeChatGateway) BotAPIBanChatSenderChat(_ context.Context, _ int64, chatID, senderChatID int64, _ int) (bool, error) {
	return true, f.call("banSender", chatID, senderChatID)
}

func (f *fakeChatGateway) BotAPIUnbanChatSenderChat(_ context.Context, _ int64, chatID, senderChatID int64) (bool, error) {
	return true, f.call("unbanSender", chatID, senderChatID)
}

func (f *fakeChatGateway) BotAPIPinChatMessage(_ context.Context, _ int64, chatID int64, messageID int, silent bool) (bool, error) {
	f.messageID, f.silent = messageID, silent
	return true, f.call("pin", chatID, 0)
}

func (f *fakeChatGateway) BotAPIUnpinChatMessage(_ context.Context, _ int64, chatID int64, messageID int) (bool, error) {
	f.messageID = messageID
	return true, f.call("unpin", chatID, 0)
}

func (f *fakeChatGateway) BotAPIUnpinAllChatMessages(_ context.Context, _ int64, chatID int64) (bool, error) {
	return true, f.call("unpinAll", chatID, 0)
}

func (f *fakeChatGateway) BotAPILeaveChat(_ context.Context, _ int64, chatID int64) (bool, error) {
	return true, f.call("leave", chatID, 0)
}

func (f *fakeChatGateway) BotAPISetChatTitle(_ context.Context, _ int64, chatID int64, title string) (bool, error) {
	f.title = title
	return true, f.call("title", chatID, 0)
}

func (f *fakeChatGateway) BotAPISetChatDescription(_ context.Context, _ int64, chatID int64, description string) (bool, error) {
	f.title = description
	return true, f.call("description", chatID, 0)
}

func (f *fakeChatGateway) BotAPISetChatPhoto(_ context.Context, _ int64, chatID int64, fileBytes []byte) (bool, error) {
	f.photo = fileBytes
	return true, f.call("photo", chatID, 0)
}

func (f *fakeChatGateway) BotAPIDeleteChatPhoto(_ context.Context, _ int64, chatID int64) (bool, error) {
	return true, f.call("deletePhoto", chatID, 0)
}

func (f *fakeChatGateway) BotAPIExportChatInviteLink(_ context.Context, _ int64, chatID int64) (string, error) {
	return "https://t.me/+primary", f.call("export", chatID, 0)
}

func (f *fakeChatGateway) inviteLink() domain.BotAPIChatInviteLink {
	return domain.BotAPIChatInviteLink{Link: "https://t.me/+x", Creator: domain.User{ID: 1001, FirstName: "Echo", Bot: true}, Name: f.invite.Name, MemberLimit: f.invite.MemberLimit}
}

func (f *fakeChatGateway) BotAPICreateChatInviteLink(_ context.Context, _ int64, chatID int64, input domain.BotAPIChatInviteLinkInput) (domain.BotAPIChatInviteLink, error) {
	f.invite = input
	return f.inviteLink(), f.call("createLink", chatID, 0)
}

func (f *fakeChatGateway) BotAPIEditChatInviteLink(_ context.Context, _ int64, chatID int64, _ string, input domain.BotAPIChatInviteLinkInput) (domain.BotAPIChatInviteLink, error) {
	f.invite = input
	return f.inviteLink(), f.call("editLink", chatID, 0)
}

func (f *fakeChatGateway) BotAPIRevokeChatInviteLink(_ context.Context, _ int64, chatID int64, _ string) (domain.BotAPIChatInviteLink, error) {
	link := f.inviteLink()
	link.IsRevoked = true
	return link, f.call("revokeLink", chatID, 0)
}

func (f *fakeChatGateway) BotAPICreateChatSubscriptionInviteLink(_ context.Context, _ int64, chatID int64, _ string, _ int, _ int64) (domain.BotAPIChatInviteLink, error) {
	f.call("createSubscriptionLink", chatID, 0)
	return domain.BotAPIChatInviteLink{}, errors.New("BOTAPI_SUBSCRIPTION_LINKS_UNSUPPORTED")
}

func (f *fakeChatGateway) BotAPIEditChatSubscriptionInviteLink(_ context.Context, _ int64, chatID int64, _, _ string) (domain.BotAPIChatInviteLink, error) {
	f.call("editSubscriptionLink", chatID, 0)
	return domain.BotAPIChatInviteLink{}, errors.New("BOTAPI_SUBSCRIPTION_LINKS_UNSUPPORTED")
}

func (f *fakeChatGateway) BotAPIProcessChatJoinRequest(_ context.Context, _ int64, chatID, userID int64, approve bool) (bool, error) {
	name := "decline"
	if approve {
		name = "approve"
	}
	return true, f.call(name, chatID, userID)
}

func (f *fakeChatGateway) BotAPIGetUserProfilePhotos(_ context.Context, _ int64, userID int64, offset, limit int) (domain.BotAPIUserProfilePhotos, error) {
	f.messageID = offset*1000 + limit
	photo := domain.Photo{ID: 9, Sizes: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "a", W: 160, H: 160, Size: 100}, {Kind: domain.PhotoSizeKindDefault, Type: "c", W: 640, H: 640, Size: 900}}}
	return domain.BotAPIUserProfilePhotos{TotalCount: 3, Photos: []domain.Photo{photo}}, f.call("photos", 0, userID)
}

func (f *fakeChatGateway) BotAPIGetUserChatBoosts(_ context.Context, _ int64, chatID, userID int64) ([]domain.BotAPIChatBoost, error) {
	user := domain.User{ID: userID, FirstName: "B"}
	return []domain.BotAPIChatBoost{{BoostID: "1:1:5", AddDate: 5, ExpirationDate: 99, Source: "premium", User: &user}}, f.call("boosts", chatID, userID)
}

func newChatTestHandler() (*fakeChatGateway, *fakeBotAPIBots, http.Handler) {
	bots := &fakeBotAPIBots{profile: domain.BotProfile{BotUserID: 1001, TokenSecret: "secret"}}
	gateway := &fakeChatGateway{fakeBotAPIGateway: &fakeBotAPIGateway{self: domain.User{ID: 1001, FirstName: "Echo", Username: "echo_bot", Bot: true}}}
	return gateway, bots, (&handler{bots: bots, gateway: gateway}).routes()
}

func decodeChatResult(t *testing.T, body []byte, into any) {
	t.Helper()
	var resp apiResponse
	if err := json.Unmarshal(body, &resp); err != nil || !resp.OK {
		t.Fatalf("response = %s err=%v", body, err)
	}
	if err := json.Unmarshal(resp.Result, into); err != nil {
		t.Fatalf("result = %s err=%v", resp.Result, err)
	}
}

func TestChatInfoEndpoints(t *testing.T) {
	gateway, bots, h := newChatTestHandler()

	rec := performBotAPIRequest(t, h, bots.profile, "getChat", `{"chat_id":-1000000000077}`)
	var chat map[string]any
	decodeChatResult(t, rec.Body.Bytes(), &chat)
	if chat["type"] != "supergroup" || chat["title"] != "Group" || chat["description"] != "desc" || chat["invite_link"] != "https://t.me/+abc" ||
		chat["slow_mode_delay"] != float64(10) || chat["max_reaction_count"] != float64(11) {
		t.Fatalf("getChat supergroup = %v", chat)
	}
	permissions, _ := chat["permissions"].(map[string]any)
	if permissions["can_send_polls"] != false || permissions["can_send_messages"] != true {
		t.Fatalf("permissions = %v", permissions)
	}
	if _, ok := chat["accepted_gift_types"].(map[string]any); !ok {
		t.Fatalf("accepted_gift_types missing: %v", chat)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getChat", `{"chat_id":2001}`)
	chat = nil
	decodeChatResult(t, rec.Body.Bytes(), &chat)
	if chat["type"] != "private" || chat["bio"] != "hi" || chat["first_name"] != "Ann" {
		t.Fatalf("getChat private = %v", chat)
	}

	gateway.member = domain.BotAPIChatMember{User: domain.User{ID: 2001, FirstName: "Ann"}, Status: domain.BotAPIChatMemberRestricted, IsMember: true,
		BannedRights: domain.ChannelBannedRights{SendPlain: true}, UntilDate: 0}
	rec = performBotAPIRequest(t, h, bots.profile, "getChatMember", `{"chat_id":-1000000000077,"user_id":2001}`)
	var member map[string]any
	decodeChatResult(t, rec.Body.Bytes(), &member)
	if member["status"] != "restricted" || member["is_member"] != true || member["can_send_messages"] != false || member["until_date"] != float64(0) {
		t.Fatalf("restricted member = %v", member)
	}
	gateway.member = domain.BotAPIChatMember{User: domain.User{ID: 2001, FirstName: "Ann"}, Status: domain.BotAPIChatMemberAdministrator, Broadcast: true,
		AdminRights: domain.ChannelAdminRights{PostMessages: true}, CustomTitle: "Ed"}
	rec = performBotAPIRequest(t, h, bots.profile, "getChatMember", `{"chat_id":-1000000000077,"user_id":2001}`)
	member = nil
	decodeChatResult(t, rec.Body.Bytes(), &member)
	if member["status"] != "administrator" || member["can_post_messages"] != true || member["custom_title"] != "Ed" || member["can_manage_chat"] != true {
		t.Fatalf("admin member = %v", member)
	}
	if _, has := member["can_pin_messages"]; has {
		t.Fatalf("channel admin has supergroup-only can_pin_messages: %v", member)
	}
	if rec := performBotAPIRequest(t, h, bots.profile, "getChatMember", `{"chat_id":-1000000000077,"user_id":"x"}`); rec.Code != http.StatusBadRequest ||
		!bytes.Contains(rec.Body.Bytes(), []byte("invalid user_id specified")) {
		t.Fatalf("bad user_id = %d %s", rec.Code, rec.Body.String())
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getChatAdministrators", `{"chat_id":-1000000000077}`)
	var admins []map[string]any
	decodeChatResult(t, rec.Body.Bytes(), &admins)
	if len(admins) != 1 || admins[0]["status"] != "creator" || admins[0]["is_anonymous"] != false {
		t.Fatalf("admins = %v", admins)
	}
	// The old method name still works, as in Telegram.
	rec = performBotAPIRequest(t, h, bots.profile, "getChatMembersCount", `{"chat_id":-1000000000077}`)
	var count int
	decodeChatResult(t, rec.Body.Bytes(), &count)
	if count != 42 {
		t.Fatalf("count = %d", count)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getUserProfilePhotos", `{"user_id":2001,"offset":1,"limit":500}`)
	var photos struct {
		TotalCount int                `json:"total_count"`
		Photos     [][]map[string]any `json:"photos"`
	}
	decodeChatResult(t, rec.Body.Bytes(), &photos)
	if photos.TotalCount != 3 || len(photos.Photos) != 1 || len(photos.Photos[0]) != 2 || gateway.messageID != 1100 {
		t.Fatalf("photos = %+v (offset/limit %d)", photos, gateway.messageID)
	}

	rec = performBotAPIRequest(t, h, bots.profile, "getUserChatBoosts", `{"chat_id":-1000000000077,"user_id":2001}`)
	var boosts struct {
		Boosts []map[string]any `json:"boosts"`
	}
	decodeChatResult(t, rec.Body.Bytes(), &boosts)
	if len(boosts.Boosts) != 1 || boosts.Boosts[0]["boost_id"] != "1:1:5" {
		t.Fatalf("boosts = %+v", boosts)
	}
}

func TestChatAdminEndpoints(t *testing.T) {
	gateway, bots, h := newChatTestHandler()
	ok := func(method, body, wantCall string) {
		t.Helper()
		rec := performBotAPIRequest(t, h, bots.profile, method, body)
		if rec.Code != http.StatusOK || gateway.calls[len(gateway.calls)-1] != wantCall {
			t.Fatalf("%s status=%d body=%s calls=%v", method, rec.Code, rec.Body.String(), gateway.calls)
		}
	}
	ok("banChatMember", `{"chat_id":-1000000000077,"user_id":2001,"until_date":1900000000}`, "ban")
	if gateway.untilDate != 1900000000 || gateway.userID != 2001 || gateway.chatID != -1000000000077 {
		t.Fatalf("ban args = %+v", gateway)
	}
	ok("kickChatMember", `{"chat_id":-1000000000077,"user_id":2001}`, "ban")
	ok("unbanChatMember", `{"chat_id":-1000000000077,"user_id":2001,"only_if_banned":true}`, "unban")
	if !gateway.onlyBanned {
		t.Fatal("only_if_banned lost")
	}

	// Legacy permissions: can_send_other_messages implies messages and media.
	ok("restrictChatMember", `{"chat_id":-1000000000077,"user_id":2001,"permissions":{"can_send_other_messages":true}}`, "restrict")
	if gateway.banned.SendPlain || gateway.banned.SendPhotos || gateway.banned.SendStickers || !gateway.banned.SendPolls || !gateway.banned.PinMessages {
		t.Fatalf("legacy restrict rights = %+v", gateway.banned)
	}
	ok("restrictChatMember", `{"chat_id":-1000000000077,"user_id":2001,"use_independent_chat_permissions":true,"permissions":{"can_send_other_messages":true},"until_date":5}`, "restrict")
	if !gateway.banned.SendPlain || !gateway.banned.SendPhotos || gateway.banned.SendStickers || gateway.banned.UntilDate != 5 {
		t.Fatalf("independent restrict rights = %+v", gateway.banned)
	}
	ok("restrictChatMember", `{"chat_id":-1000000000077,"user_id":2001,"permissions":{}}`, "restrict")
	if !gateway.banned.SendMessages || !gateway.banned.SendMedia {
		t.Fatalf("mute-all rights = %+v", gateway.banned)
	}
	if rec := performBotAPIRequest(t, h, bots.profile, "restrictChatMember", `{"chat_id":-1000000000077,"user_id":2001}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("restrict without permissions = %d %s", rec.Code, rec.Body.String())
	}

	ok("promoteChatMember", `{"chat_id":-1000000000077,"user_id":2001,"can_pin_messages":true,"can_manage_voice_chats":true}`, "promote")
	if !gateway.admin.PinMessages || !gateway.admin.ManageCall || gateway.admin.BanUsers || gateway.restrictSet {
		t.Fatalf("promote rights = %+v restrictSet=%v", gateway.admin, gateway.restrictSet)
	}
	ok("promoteChatMember", `{"chat_id":-1000000000077,"user_id":2001,"can_restrict_members":false}`, "promote")
	if !gateway.restrictSet {
		t.Fatal("explicit can_restrict_members not reported")
	}
	ok("setChatAdministratorCustomTitle", `{"chat_id":-1000000000077,"user_id":2001,"custom_title":"Mod"}`, "customTitle")
	ok("setChatPermissions", `{"chat_id":-1000000000077,"permissions":{"can_send_messages":true,"can_send_polls":true},"use_independent_chat_permissions":true}`, "permissions")
	if gateway.banned.SendPlain || gateway.banned.SendPolls || !gateway.banned.SendPhotos {
		t.Fatalf("setChatPermissions rights = %+v", gateway.banned)
	}
	ok("banChatSenderChat", `{"chat_id":-1000000000077,"sender_chat_id":-1000000000088}`, "banSender")
	ok("pinChatMessage", `{"chat_id":-1000000000077,"message_id":9,"disable_notification":true}`, "pin")
	if gateway.messageID != 9 || !gateway.silent {
		t.Fatalf("pin args = %+v", gateway)
	}
	ok("unpinChatMessage", `{"chat_id":-1000000000077}`, "unpin")
	if gateway.messageID != 0 {
		t.Fatalf("unpin without id = %d", gateway.messageID)
	}
	ok("unpinAllChatMessages", `{"chat_id":-1000000000077}`, "unpinAll")
	ok("leaveChat", `{"chat_id":-1000000000077}`, "leave")
	ok("setChatTitle", `{"chat_id":-1000000000077,"title":"New"}`, "title")
	if rec := performBotAPIRequest(t, h, bots.profile, "setChatTitle", `{"chat_id":-1000000000077,"title":""}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty title = %d", rec.Code)
	}
	ok("setChatDescription", `{"chat_id":-1000000000077,"description":"D"}`, "description")
	ok("deleteChatPhoto", `{"chat_id":-1000000000077}`, "deletePhoto")

	ok("exportChatInviteLink", `{"chat_id":-1000000000077}`, "export")
	rec := performBotAPIRequest(t, h, bots.profile, "createChatInviteLink", `{"chat_id":-1000000000077,"name":"promo","member_limit":5}`)
	var link map[string]any
	decodeChatResult(t, rec.Body.Bytes(), &link)
	if link["name"] != "promo" || link["member_limit"] != float64(5) || link["is_primary"] != false || link["creator"] == nil {
		t.Fatalf("createChatInviteLink = %v", link)
	}
	ok("editChatInviteLink", `{"chat_id":-1000000000077,"invite_link":"https://t.me/+x","name":"n"}`, "editLink")
	rec = performBotAPIRequest(t, h, bots.profile, "revokeChatInviteLink", `{"chat_id":-1000000000077,"invite_link":"https://t.me/+x"}`)
	decodeChatResult(t, rec.Body.Bytes(), &link)
	if link["is_revoked"] != true {
		t.Fatalf("revoke = %v", link)
	}
	rec = performBotAPIRequest(t, h, bots.profile, "createChatSubscriptionInviteLink", `{"chat_id":-1000000000077,"subscription_period":2592000,"subscription_price":5}`)
	if rec.Code != http.StatusBadRequest || !bytes.Contains(rec.Body.Bytes(), []byte("subscription invite links are not supported")) {
		t.Fatalf("subscription link = %d %s", rec.Code, rec.Body.String())
	}
	ok("approveChatJoinRequest", `{"chat_id":-1000000000077,"user_id":2001}`, "approve")
	ok("declineChatJoinRequest", `{"chat_id":-1000000000077,"user_id":2001}`, "decline")
}

// Gateway errors keep Telegram's texts, per method where TDLib has one.
func TestChatErrorTexts(t *testing.T) {
	gateway, bots, h := newChatTestHandler()
	cases := []struct {
		method, body, marker string
		status               int
		want                 string
	}{
		{"banChatMember", `{"chat_id":-1000000000077,"user_id":2}`, "CHAT_ADMIN_REQUIRED", 400, "Bad Request: not enough rights to restrict/unrestrict chat member"},
		{"pinChatMessage", `{"chat_id":-1000000000077,"message_id":2}`, "CHAT_ADMIN_REQUIRED", 400, "Bad Request: not enough rights to manage pinned messages in the chat"},
		{"pinChatMessage", `{"chat_id":-1000000000077,"message_id":2}`, "MESSAGE_ID_INVALID", 400, "Bad Request: message to pin not found"},
		{"unpinChatMessage", `{"chat_id":-1000000000077,"message_id":2}`, "MESSAGE_ID_INVALID", 400, "Bad Request: message to unpin not found"},
		{"banChatMember", `{"chat_id":2001,"user_id":2}`, "BOTAPI_PRIVATE_MEMBER_STATUS", 400, "Bad Request: chat member status can't be changed in private chats"},
		{"getChatMember", `{"chat_id":-1000000000077,"user_id":2}`, "BOT_KICKED_FROM_SUPERGROUP", 403, "Forbidden: bot was kicked from the supergroup chat"},
		{"getChatMember", `{"chat_id":-1000000000077,"user_id":2}`, "BOTAPI_MEMBER_LIST_INACCESSIBLE", 400, "Bad Request: member list is inaccessible"},
		{"getChatMember", `{"chat_id":-1000000000077,"user_id":2}`, "USER_NOT_FOUND", 400, "Bad Request: user not found"},
		{"promoteChatMember", `{"chat_id":-1000000000077,"user_id":2}`, "USER_CREATOR", 400, "Bad Request: can't demote chat creator"},
		{"exportChatInviteLink", `{"chat_id":-1000000000077}`, "CHAT_ADMIN_REQUIRED", 400, "Bad Request: not enough rights to manage chat invite link"},
		{"getChatAdministrators", `{"chat_id":2001}`, "BOTAPI_NO_PRIVATE_ADMINS", 400, "Bad Request: there are no administrators in the private chat"},
	}
	for _, tc := range cases {
		gateway.err = errors.New(tc.marker)
		rec := performBotAPIRequest(t, h, bots.profile, tc.method, tc.body)
		var resp apiResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if rec.Code != tc.status || resp.Description != tc.want {
			t.Fatalf("%s %s: %d %q, want %d %q", tc.method, tc.marker, rec.Code, resp.Description, tc.status, tc.want)
		}
	}
	// Methods outside the chat set keep their own texts.
	if got := telegramAPIError(400, "CHAT_ADMIN_REQUIRED", "sendmessage").Description; got != "Bad Request: CHAT_ADMIN_REQUIRED" {
		t.Fatalf("sendMessage CHAT_ADMIN_REQUIRED = %q", got)
	}
}

func TestSetChatPhotoNeedsUpload(t *testing.T) {
	gateway, bots, h := newChatTestHandler()
	if rec := performBotAPIRequest(t, h, bots.profile, "setChatPhoto", `{"chat_id":-1000000000077,"photo":"AgADfileid"}`); rec.Code != http.StatusBadRequest ||
		!bytes.Contains(rec.Body.Bytes(), []byte("photo must be uploaded as an InputFile")) {
		t.Fatalf("setChatPhoto with file_id = %d %s", rec.Code, rec.Body.String())
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("chat_id", "-1000000000077")
	part, _ := form.CreateFormFile("photo", "p.jpg")
	_, _ = part.Write([]byte("jpegbytes"))
	_ = form.Close()
	token := domain.FormatBotToken(bots.profile.BotUserID, bots.profile.TokenSecret)
	req := httptest.NewRequest(http.MethodPost, "/bot"+token+"/setChatPhoto", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || string(gateway.photo) != "jpegbytes" {
		t.Fatalf("setChatPhoto upload = %d %s photo=%q", rec.Code, rec.Body.String(), gateway.photo)
	}

	// A gateway without the chat surface answers 404 METHOD_NOT_FOUND.
	plain := (&handler{bots: bots, gateway: gateway.fakeBotAPIGateway}).routes()
	if rec := performBotAPIRequest(t, plain, bots.profile, "getChat", `{"chat_id":1}`); rec.Code != http.StatusNotFound {
		t.Fatalf("plain gateway getChat = %d", rec.Code)
	}
}
