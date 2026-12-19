package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Bot API chat information and chat administration (wave2-chat): getChat,
// getChatMember, getChatAdministrators, getChatMemberCount, ban/unban/
// restrict/promote, custom titles, permissions, pins, leaveChat, title,
// description and photo, invite links, join requests, getUserProfilePhotos
// and getUserChatBoosts.

// ChatGatewayService carries the chat methods. Optional surface reached by
// type assertion; gateway_contract_test pins rpc.Router to it.
type ChatGatewayService interface {
	BotAPIGetChat(ctx context.Context, botID, chatID int64) (domain.BotAPIChatFullInfo, error)
	BotAPIGetChatMember(ctx context.Context, botID, chatID, userID int64) (domain.BotAPIChatMember, error)
	BotAPIGetChatAdministrators(ctx context.Context, botID, chatID int64) ([]domain.BotAPIChatMember, error)
	BotAPIGetChatMemberCount(ctx context.Context, botID, chatID int64) (int, error)

	BotAPIBanChatMember(ctx context.Context, botID, chatID, userID int64, untilDate int, revokeMessages bool) (bool, error)
	BotAPIUnbanChatMember(ctx context.Context, botID, chatID, userID int64, onlyIfBanned bool) (bool, error)
	BotAPIRestrictChatMember(ctx context.Context, botID, chatID, userID int64, rights domain.ChannelBannedRights) (bool, error)
	BotAPIPromoteChatMember(ctx context.Context, botID, chatID, userID int64, rights domain.ChannelAdminRights, canRestrictMembersSet bool) (bool, error)
	BotAPISetChatAdministratorCustomTitle(ctx context.Context, botID, chatID, userID int64, customTitle string) (bool, error)
	BotAPISetChatPermissions(ctx context.Context, botID, chatID int64, rights domain.ChannelBannedRights) (bool, error)
	BotAPIBanChatSenderChat(ctx context.Context, botID, chatID, senderChatID int64, untilDate int) (bool, error)
	BotAPIUnbanChatSenderChat(ctx context.Context, botID, chatID, senderChatID int64) (bool, error)

	BotAPIPinChatMessage(ctx context.Context, botID, chatID int64, messageID int, silent bool) (bool, error)
	BotAPIUnpinChatMessage(ctx context.Context, botID, chatID int64, messageID int) (bool, error)
	BotAPIUnpinAllChatMessages(ctx context.Context, botID, chatID int64) (bool, error)
	BotAPILeaveChat(ctx context.Context, botID, chatID int64) (bool, error)

	BotAPISetChatTitle(ctx context.Context, botID, chatID int64, title string) (bool, error)
	BotAPISetChatDescription(ctx context.Context, botID, chatID int64, description string) (bool, error)
	BotAPISetChatPhoto(ctx context.Context, botID, chatID int64, fileBytes []byte) (bool, error)
	BotAPIDeleteChatPhoto(ctx context.Context, botID, chatID int64) (bool, error)

	BotAPIExportChatInviteLink(ctx context.Context, botID, chatID int64) (string, error)
	BotAPICreateChatInviteLink(ctx context.Context, botID, chatID int64, input domain.BotAPIChatInviteLinkInput) (domain.BotAPIChatInviteLink, error)
	BotAPIEditChatInviteLink(ctx context.Context, botID, chatID int64, link string, input domain.BotAPIChatInviteLinkInput) (domain.BotAPIChatInviteLink, error)
	BotAPIRevokeChatInviteLink(ctx context.Context, botID, chatID int64, link string) (domain.BotAPIChatInviteLink, error)
	BotAPICreateChatSubscriptionInviteLink(ctx context.Context, botID, chatID int64, name string, period int, price int64) (domain.BotAPIChatInviteLink, error)
	BotAPIEditChatSubscriptionInviteLink(ctx context.Context, botID, chatID int64, link, name string) (domain.BotAPIChatInviteLink, error)
	BotAPIProcessChatJoinRequest(ctx context.Context, botID, chatID, userID int64, approve bool) (bool, error)

	BotAPIGetUserProfilePhotos(ctx context.Context, botID, userID int64, offset, limit int) (domain.BotAPIUserProfilePhotos, error)
	BotAPIGetUserChatBoosts(ctx context.Context, botID, chatID, userID int64) ([]domain.BotAPIChatBoost, error)
}

// dispatchChat routes the chat methods; ok=false means the method is not one
// of them.
func (h *handler) dispatchChat(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "getchat", "getchatmember", "getchatadministrators", "getchatmembercount", "getchatmemberscount",
		"banchatmember", "kickchatmember", "unbanchatmember", "restrictchatmember", "promotechatmember",
		"setchatadministratorcustomtitle", "setchatpermissions", "banchatsenderchat", "unbanchatsenderchat",
		"pinchatmessage", "unpinchatmessage", "unpinallchatmessages", "leavechat",
		"setchattitle", "setchatdescription", "setchatphoto", "deletechatphoto",
		"exportchatinvitelink", "createchatinvitelink", "editchatinvitelink", "revokechatinvitelink",
		"createchatsubscriptioninvitelink", "editchatsubscriptioninvitelink",
		"approvechatjoinrequest", "declinechatjoinrequest",
		"getuserprofilephotos", "getuserchatboosts":
	default:
		return false
	}
	gateway, ok := h.gateway.(ChatGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
		return true
	}
	var (
		values map[string]string
		files  map[string]uploadedFile
		err    error
	)
	if method == "setchatphoto" {
		values, files, err = requestValuesWithFiles(r)
	} else {
		values, err = requestValues(r)
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, apiRequestErrorMarker(err))
		return true
	}
	c := chatCall{h: h, w: w, r: r, ctx: r.Context(), botID: botID, values: values, files: files, gateway: gateway}
	switch method {
	case "getuserprofilephotos":
		c.getUserProfilePhotos()
		return true
	}
	chatID, ok := h.resolveChatID(c.ctx, botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return true
	}
	c.chatID = chatID
	switch method {
	case "getchat":
		c.getChat()
	case "getchatmember":
		c.withUser(func(userID int64) {
			member, err := gateway.BotAPIGetChatMember(c.ctx, botID, chatID, userID)
			c.reply(apiChatMemberOrNil(member, err), err)
		})
	case "getchatadministrators":
		members, err := gateway.BotAPIGetChatAdministrators(c.ctx, botID, chatID)
		out := make([]map[string]any, 0, len(members))
		for _, member := range members {
			out = append(out, apiChatMember(member))
		}
		c.reply(out, err)
	case "getchatmembercount", "getchatmemberscount":
		count, err := gateway.BotAPIGetChatMemberCount(c.ctx, botID, chatID)
		c.reply(count, err)
	case "banchatmember", "kickchatmember":
		c.withUser(func(userID int64) {
			c.replyBool(gateway.BotAPIBanChatMember(c.ctx, botID, chatID, userID, apiInt(values["until_date"], 0), apiBool(values["revoke_messages"])))
		})
	case "unbanchatmember":
		c.withUser(func(userID int64) {
			c.replyBool(gateway.BotAPIUnbanChatMember(c.ctx, botID, chatID, userID, apiBool(values["only_if_banned"])))
		})
	case "restrictchatmember":
		c.withUser(func(userID int64) {
			rights, err := botAPIChatPermissionsFromAPI(values["permissions"], apiBool(values["use_independent_chat_permissions"]))
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, err.Error())
				return
			}
			rights.UntilDate = apiInt(values["until_date"], 0)
			c.replyBool(gateway.BotAPIRestrictChatMember(c.ctx, botID, chatID, userID, rights))
		})
	case "promotechatmember":
		c.withUser(func(userID int64) {
			rights, restrictSet := botAPIAdminRightsFromAPI(values)
			c.replyBool(gateway.BotAPIPromoteChatMember(c.ctx, botID, chatID, userID, rights, restrictSet))
		})
	case "setchatadministratorcustomtitle":
		c.withUser(func(userID int64) {
			c.replyBool(gateway.BotAPISetChatAdministratorCustomTitle(c.ctx, botID, chatID, userID, values["custom_title"]))
		})
	case "setchatpermissions":
		rights, err := botAPIChatPermissionsFromAPI(values["permissions"], apiBool(values["use_independent_chat_permissions"]))
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return true
		}
		c.replyBool(gateway.BotAPISetChatPermissions(c.ctx, botID, chatID, rights))
	case "banchatsenderchat", "unbanchatsenderchat":
		senderChatID, ok := parsePositiveOrNegativeID(values["sender_chat_id"])
		if !ok {
			if strings.TrimSpace(values["sender_chat_id"]) == "" { // wave3-small
				writeAPIError(w, http.StatusBadRequest, "BOTAPI_SENDER_CHAT_ID_EMPTY")
				return true
			}
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_SENDER_CHAT_ID_INVALID")
			return true
		}
		if method == "banchatsenderchat" {
			c.replyBool(gateway.BotAPIBanChatSenderChat(c.ctx, botID, chatID, senderChatID, apiInt(values["until_date"], 0)))
		} else {
			c.replyBool(gateway.BotAPIUnbanChatSenderChat(c.ctx, botID, chatID, senderChatID))
		}
	case "pinchatmessage":
		if !c.noBusinessConnection() {
			return true
		}
		messageID := apiInt(values["message_id"], 0)
		if messageID <= 0 {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
			return true
		}
		c.replyBool(gateway.BotAPIPinChatMessage(c.ctx, botID, chatID, messageID, apiBool(values["disable_notification"])))
	case "unpinchatmessage":
		if !c.noBusinessConnection() {
			return true
		}
		messageID := apiInt(values["message_id"], 0)
		if messageID < 0 {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
			return true
		}
		c.replyBool(gateway.BotAPIUnpinChatMessage(c.ctx, botID, chatID, messageID))
	case "unpinallchatmessages":
		c.replyBool(gateway.BotAPIUnpinAllChatMessages(c.ctx, botID, chatID))
	case "leavechat":
		c.replyBool(gateway.BotAPILeaveChat(c.ctx, botID, chatID))
	case "setchattitle":
		title := strings.TrimSpace(values["title"])
		if title == "" {
			writeAPIError(w, http.StatusBadRequest, "CHAT_TITLE_EMPTY")
			return true
		}
		if len([]rune(title)) > 128 {
			writeAPIError(w, http.StatusBadRequest, "CHAT_TITLE_TOO_LONG")
			return true
		}
		c.replyBool(gateway.BotAPISetChatTitle(c.ctx, botID, chatID, title))
	case "setchatdescription":
		c.replyBool(gateway.BotAPISetChatDescription(c.ctx, botID, chatID, values["description"]))
	case "setchatphoto":
		c.setChatPhoto()
	case "deletechatphoto":
		c.replyBool(gateway.BotAPIDeleteChatPhoto(c.ctx, botID, chatID))
	case "exportchatinvitelink":
		link, err := gateway.BotAPIExportChatInviteLink(c.ctx, botID, chatID)
		c.reply(link, err)
	case "createchatinvitelink", "editchatinvitelink":
		input := botAPIInviteLinkInput(values)
		var (
			link domain.BotAPIChatInviteLink
			err  error
		)
		if method == "createchatinvitelink" {
			link, err = gateway.BotAPICreateChatInviteLink(c.ctx, botID, chatID, input)
		} else {
			raw := strings.TrimSpace(values["invite_link"])
			if raw == "" {
				writeAPIError(w, http.StatusBadRequest, "INVITE_HASH_EMPTY")
				return true
			}
			link, err = gateway.BotAPIEditChatInviteLink(c.ctx, botID, chatID, raw, input)
		}
		c.reply(apiChatInviteLinkOrNil(link, err), err)
	case "revokechatinvitelink":
		raw := strings.TrimSpace(values["invite_link"])
		if raw == "" {
			writeAPIError(w, http.StatusBadRequest, "INVITE_HASH_EMPTY")
			return true
		}
		link, err := gateway.BotAPIRevokeChatInviteLink(c.ctx, botID, chatID, raw)
		c.reply(apiChatInviteLinkOrNil(link, err), err)
	case "createchatsubscriptioninvitelink":
		link, err := gateway.BotAPICreateChatSubscriptionInviteLink(c.ctx, botID, chatID, values["name"],
			apiInt(values["subscription_period"], 0), int64(apiInt(values["subscription_price"], 0)))
		c.reply(apiChatInviteLinkOrNil(link, err), err)
	case "editchatsubscriptioninvitelink":
		link, err := gateway.BotAPIEditChatSubscriptionInviteLink(c.ctx, botID, chatID, strings.TrimSpace(values["invite_link"]), values["name"])
		c.reply(apiChatInviteLinkOrNil(link, err), err)
	case "approvechatjoinrequest", "declinechatjoinrequest":
		c.withUser(func(userID int64) {
			c.replyBool(gateway.BotAPIProcessChatJoinRequest(c.ctx, botID, chatID, userID, method == "approvechatjoinrequest"))
		})
	case "getuserchatboosts":
		c.withUser(func(userID int64) {
			boosts, err := gateway.BotAPIGetUserChatBoosts(c.ctx, botID, chatID, userID)
			out := make([]map[string]any, 0, len(boosts))
			for _, boost := range boosts {
				out = append(out, apiChatBoost(boost))
			}
			c.reply(map[string]any{"boosts": out}, err)
		})
	}
	return true
}

// apiRequestErrorMarker keeps the upload errors of requestValuesWithFiles.
func apiRequestErrorMarker(err error) string {
	switch err.Error() {
	case "FILE_TOO_BIG", "FILE_ID_INVALID":
		return err.Error()
	}
	return "BAD_REQUEST"
}

// chatCall is one chat method call.
type chatCall struct {
	h       *handler
	w       http.ResponseWriter
	r       *http.Request
	ctx     context.Context
	botID   int64
	chatID  int64
	values  map[string]string
	files   map[string]uploadedFile
	gateway ChatGatewayService
}

func (c chatCall) reply(result any, err error) {
	if err != nil {
		writeGatewayError(c.w, err)
		return
	}
	writeAPIOK(c.w, result)
}

func (c chatCall) replyBool(ok bool, err error) {
	c.reply(ok, err)
}

// withUser parses user_id (a positive integer; Telegram: "invalid user_id
// specified").
func (c chatCall) withUser(fn func(userID int64)) {
	userID, err := strconv.ParseInt(strings.TrimSpace(c.values["user_id"]), 10, 64)
	if err != nil || userID <= 0 {
		writeAPIError(c.w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	fn(userID)
}

// noBusinessConnection refuses business_connection_id: business accounts are
// not supported on this server.
func (c chatCall) noBusinessConnection() bool {
	if strings.TrimSpace(c.values["business_connection_id"]) != "" {
		writeAPIError(c.w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return false
	}
	return true
}

func (c chatCall) getChat() {
	info, err := c.gateway.BotAPIGetChat(c.ctx, c.botID, c.chatID)
	if err != nil {
		writeGatewayError(c.w, err)
		return
	}
	out := apiChatFullInfo(info)
	if info.PinnedMessage != nil {
		users := []domain.User(nil)
		if info.User != nil {
			users = append(users, *info.User)
		}
		if self, err := c.h.gateway.BotAPISelf(c.ctx, c.botID); err == nil && self.ID != 0 {
			users = append(users, self)
		}
		out["pinned_message"] = c.h.apiResultMessage(c.ctx, c.botID, *info.PinnedMessage, users)
	}
	writeAPIOK(c.w, out)
}

func (c chatCall) getUserProfilePhotos() {
	c.withUser(func(userID int64) {
		// Client.cpp: offset defaults to 0 (min 0), limit to 100 (1..100).
		offset := int(tdInteger(c.values["offset"], 0, 0, 1<<31-1))
		limit := int(tdInteger(c.values["limit"], 100, 1, 100))
		photos, err := c.gateway.BotAPIGetUserProfilePhotos(c.ctx, c.botID, userID, offset, limit)
		if err != nil {
			writeGatewayError(c.w, err)
			return
		}
		list := make([][]map[string]any, 0, len(photos.Photos))
		for _, photo := range photos.Photos {
			list = append(list, apiPhotoSizes(photo))
		}
		writeAPIOK(c.w, map[string]any{"total_count": photos.TotalCount, "photos": list})
	})
}

// setChatPhoto takes the photo as a new upload only, as Telegram does
// ("Photo must be uploaded as an InputFile").
func (c chatCall) setChatPhoto() {
	raw := strings.TrimSpace(c.values["photo"])
	var file uploadedFile
	found := false
	if field, attach := strings.CutPrefix(raw, "attach://"); attach {
		file, found = c.files[field]
	} else {
		file, found = c.files["photo"]
	}
	if !found || len(file.Bytes) == 0 {
		if raw == "" {
			writeAPIError(c.w, http.StatusBadRequest, "BOTAPI_NO_PHOTO")
		} else {
			writeAPIError(c.w, http.StatusBadRequest, "BOTAPI_PHOTO_NOT_UPLOADED")
		}
		return
	}
	c.replyBool(c.gateway.BotAPISetChatPhoto(c.ctx, c.botID, c.chatID, file.Bytes))
}

// botAPIInviteLinkInput reads create/editChatInviteLink parameters.
func botAPIInviteLinkInput(values map[string]string) domain.BotAPIChatInviteLinkInput {
	in := domain.BotAPIChatInviteLinkInput{
		Name:               values["name"],
		ExpireDate:         apiInt(values["expire_date"], 0),
		MemberLimit:        apiInt(values["member_limit"], 0),
		CreatesJoinRequest: apiBool(values["creates_join_request"]),
	}
	_, in.HasName = values["name"]
	_, in.HasExpireDate = values["expire_date"]
	_, in.HasMemberLimit = values["member_limit"]
	_, in.HasCreatesJoinRequest = values["creates_join_request"]
	return in
}

// botAPIAdminRightsFromAPI reads promoteChatMember's can_* flags (all false
// by default). can_manage_voice_chats is the old name of
// can_manage_video_chats. restrictSet reports an explicit
// can_restrict_members, which Client.cpp needs for channels.
func botAPIAdminRightsFromAPI(values map[string]string) (domain.ChannelAdminRights, bool) {
	flag := func(name string) bool { return apiBool(values[name]) }
	rights := domain.ChannelAdminRights{
		Anonymous:            flag("is_anonymous"),
		ManageChat:           flag("can_manage_chat"),
		DeleteMessages:       flag("can_delete_messages"),
		ManageCall:           flag("can_manage_video_chats") || flag("can_manage_voice_chats"),
		BanUsers:             flag("can_restrict_members"),
		AddAdmins:            flag("can_promote_members"),
		ChangeInfo:           flag("can_change_info"),
		InviteUsers:          flag("can_invite_users"),
		PostStories:          flag("can_post_stories"),
		EditStories:          flag("can_edit_stories"),
		DeleteStories:        flag("can_delete_stories"),
		PostMessages:         flag("can_post_messages"),
		EditMessages:         flag("can_edit_messages"),
		PinMessages:          flag("can_pin_messages"),
		ManageTopics:         flag("can_manage_topics"),
		ManageDirectMessages: flag("can_manage_direct_messages"),
		ManageRanks:          flag("can_manage_tags"),
	}
	_, restrictSet := values["can_restrict_members"]
	return rights, restrictSet
}

// botAPIChatPermissionsFromAPI turns a ChatPermissions object into the
// banned rights (true = forbidden). Without use_independent_chat_permissions
// the Bot API's implications apply: can_send_other_messages and
// can_add_web_page_previews imply can_send_messages and every media
// permission, can_send_polls implies can_send_messages. The old
// can_send_media_messages sets the media permissions that are not given.
func botAPIChatPermissionsFromAPI(raw string, independent bool) (domain.ChannelBannedRights, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.ChannelBannedRights{}, errors.New("BOTAPI_PERMISSIONS_REQUIRED")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &object); err != nil || object == nil {
		return domain.ChannelBannedRights{}, errors.New("BOTAPI_PERMISSIONS_INVALID")
	}
	has := func(name string) bool { _, ok := object[name]; return ok }
	get := func(name string) bool {
		value, ok := object[name]
		if !ok {
			return false
		}
		text := strings.TrimSpace(string(value))
		if unquoted, err := strconv.Unquote(text); err == nil {
			text = unquoted
		}
		return apiBool(text)
	}
	messages := get("can_send_messages")
	media := map[string]bool{}
	mediaKeys := []string{"can_send_audios", "can_send_documents", "can_send_photos", "can_send_videos", "can_send_video_notes", "can_send_voice_notes"}
	legacyMedia, hasLegacyMedia := get("can_send_media_messages"), has("can_send_media_messages")
	for _, key := range mediaKeys {
		if has(key) || !hasLegacyMedia {
			media[key] = get(key)
		} else {
			media[key] = legacyMedia
		}
	}
	polls := get("can_send_polls")
	other := get("can_send_other_messages")
	previews := get("can_add_web_page_previews")
	if !independent {
		if other || previews {
			messages = true
			for _, key := range mediaKeys {
				media[key] = true
			}
		}
		if polls {
			messages = true
		}
	}
	rights := domain.ChannelBannedRights{
		SendPlain:       !messages,
		SendAudios:      !media["can_send_audios"],
		SendDocs:        !media["can_send_documents"],
		SendPhotos:      !media["can_send_photos"],
		SendVideos:      !media["can_send_videos"],
		SendRoundvideos: !media["can_send_video_notes"],
		SendVoices:      !media["can_send_voice_notes"],
		SendPolls:       !polls,
		SendStickers:    !other,
		SendGifs:        !other,
		SendGames:       !other,
		SendInline:      !other,
		EmbedLinks:      !previews,
		ChangeInfo:      !get("can_change_info"),
		InviteUsers:     !get("can_invite_users"),
		PinMessages:     !get("can_pin_messages"),
		ManageTopics:    !get("can_manage_topics"),
		EditRank:        !get("can_edit_tag"),
	}
	if !has("can_manage_topics") {
		// Client.cpp: can_manage_topics defaults to can_pin_messages.
		rights.ManageTopics = rights.PinMessages
	}
	allMedia := rights.SendAudios && rights.SendDocs && rights.SendPhotos && rights.SendVideos && rights.SendRoundvideos && rights.SendVoices
	rights.SendMedia = allMedia && rights.SendStickers && rights.SendPolls
	rights.SendMessages = rights.SendMedia && rights.SendPlain
	return rights, nil
}

// apiChatPermissions is the Bot API ChatPermissions of banned rights.
func apiChatPermissions(rights domain.ChannelBannedRights) map[string]any {
	media := func(banned bool) bool { return !banned && !rights.SendMedia && !rights.SendMessages }
	return map[string]any{
		"can_send_messages":         !rights.SendPlain && !rights.SendMessages,
		"can_send_audios":           media(rights.SendAudios),
		"can_send_documents":        media(rights.SendDocs),
		"can_send_photos":           media(rights.SendPhotos),
		"can_send_videos":           media(rights.SendVideos),
		"can_send_video_notes":      media(rights.SendRoundvideos),
		"can_send_voice_notes":      media(rights.SendVoices),
		"can_send_polls":            media(rights.SendPolls),
		"can_send_other_messages":   media(rights.SendStickers || rights.SendGifs),
		"can_add_web_page_previews": media(rights.EmbedLinks),
		"can_change_info":           !rights.ChangeInfo,
		"can_invite_users":          !rights.InviteUsers,
		"can_pin_messages":          !rights.PinMessages,
		"can_manage_topics":         !rights.ManageTopics,
		"can_edit_tag":              !rights.EditRank,
	}
}

func apiChatMemberOrNil(member domain.BotAPIChatMember, err error) any {
	if err != nil {
		return nil
	}
	return apiChatMember(member)
}

// apiChatMember is the Bot API ChatMember (Client.cpp JsonChatMember).
func apiChatMember(m domain.BotAPIChatMember) map[string]any {
	out := map[string]any{
		"user":   apiUser(m.User),
		"status": string(m.Status),
	}
	switch m.Status {
	case domain.BotAPIChatMemberCreator:
		out["is_anonymous"] = m.IsAnonymous
		if m.CustomTitle != "" {
			out["custom_title"] = m.CustomTitle
		}
	case domain.BotAPIChatMemberAdministrator:
		out["can_be_edited"] = m.CanBeEdited
		for key, value := range apiAdministratorRights(m.AdminRights, m.Broadcast) {
			out[key] = value
		}
		if m.CustomTitle != "" {
			out["custom_title"] = m.CustomTitle
		}
	case domain.BotAPIChatMemberMember:
		if m.CustomTitle != "" {
			out["tag"] = m.CustomTitle
		}
		if m.UntilDate > 0 {
			out["until_date"] = m.UntilDate
		}
	case domain.BotAPIChatMemberRestricted:
		if m.CustomTitle != "" {
			out["tag"] = m.CustomTitle
		}
		out["is_member"] = m.IsMember
		for key, value := range apiChatPermissions(m.BannedRights) {
			out[key] = value
		}
		out["until_date"] = m.UntilDate
	case domain.BotAPIChatMemberKicked:
		out["until_date"] = m.UntilDate
	}
	return out
}

// apiAdministratorRights is the Bot API ChatAdministratorRights; the
// channel-only and supergroup-only rights are written for that chat type.
func apiAdministratorRights(rights domain.ChannelAdminRights, broadcast bool) map[string]any {
	out := map[string]any{
		"is_anonymous":           rights.Anonymous,
		"can_manage_chat":        rights.ManageChat || rights != (domain.ChannelAdminRights{}),
		"can_delete_messages":    rights.DeleteMessages,
		"can_manage_video_chats": rights.ManageCall,
		"can_manage_voice_chats": rights.ManageCall,
		"can_restrict_members":   rights.BanUsers,
		"can_promote_members":    rights.AddAdmins,
		"can_change_info":        rights.ChangeInfo,
		"can_invite_users":       rights.InviteUsers,
		"can_post_stories":       rights.PostStories,
		"can_edit_stories":       rights.EditStories,
		"can_delete_stories":     rights.DeleteStories,
	}
	if broadcast {
		out["can_post_messages"] = rights.PostMessages
		out["can_edit_messages"] = rights.EditMessages
		out["can_manage_direct_messages"] = rights.ManageDirectMessages
	} else {
		out["can_pin_messages"] = rights.PinMessages
		out["can_manage_topics"] = rights.ManageTopics
	}
	return out
}

func apiChatInviteLinkOrNil(link domain.BotAPIChatInviteLink, err error) any {
	if err != nil {
		return nil
	}
	return apiChatInviteLink(link)
}

// apiChatInviteLink is the Bot API ChatInviteLink (Client.cpp JsonChatInviteLink).
func apiChatInviteLink(link domain.BotAPIChatInviteLink) map[string]any {
	out := map[string]any{
		"invite_link":          link.Link,
		"creator":              apiUser(link.Creator),
		"creates_join_request": link.CreatesJoinRequest,
		"is_primary":           link.IsPrimary,
		"is_revoked":           link.IsRevoked,
	}
	if link.Name != "" {
		out["name"] = link.Name
	}
	if link.ExpireDate > 0 {
		out["expire_date"] = link.ExpireDate
	}
	if link.MemberLimit > 0 {
		out["member_limit"] = link.MemberLimit
	}
	if link.PendingJoinRequestCount > 0 {
		out["pending_join_request_count"] = link.PendingJoinRequestCount
	}
	if link.SubscriptionPeriod > 0 { // wave3-money
		out["subscription_period"] = link.SubscriptionPeriod
		out["subscription_price"] = link.SubscriptionPrice
	}
	return out
}

// apiChatBoost is the Bot API ChatBoost.
func apiChatBoost(boost domain.BotAPIChatBoost) map[string]any {
	source := map[string]any{"source": boost.Source}
	switch boost.Source {
	case "giveaway":
		source["giveaway_message_id"] = boost.GiveawayMessageID
		if boost.PrizeStarCount > 0 {
			source["prize_star_count"] = boost.PrizeStarCount
		}
		if boost.User != nil {
			source["user"] = apiUser(*boost.User)
		} else if boost.IsUnclaimed {
			source["is_unclaimed"] = true
		}
	default:
		if boost.User != nil {
			source["user"] = apiUser(*boost.User)
		}
	}
	return map[string]any{
		"boost_id":        boost.BoostID,
		"add_date":        boost.AddDate,
		"expiration_date": boost.ExpirationDate,
		"source":          source,
	}
}

// apiChatPhoto is the Bot API ChatPhoto: the smallest and the largest
// downloadable size of the chat's current photo.
func apiChatPhoto(photo domain.Photo) map[string]any {
	sizes := apiPhotoSizes(photo)
	if len(sizes) == 0 {
		return nil
	}
	small, big := sizes[0], sizes[0]
	area := func(size map[string]any) int {
		w, _ := size["width"].(int)
		h, _ := size["height"].(int)
		return w * h
	}
	for _, size := range sizes[1:] {
		if area(size) < area(small) {
			small = size
		}
		if area(size) > area(big) {
			big = size
		}
	}
	return map[string]any{
		"small_file_id":        small["file_id"],
		"small_file_unique_id": small["file_unique_id"],
		"big_file_id":          big["file_id"],
		"big_file_unique_id":   big["file_unique_id"],
	}
}

// apiAccentColorID is accent_color_id: the chosen color, or Telegram's
// default of id % 7.
func apiAccentColorID(color domain.PeerColor, id int64) int {
	if color.HasColor {
		return color.Color
	}
	if id < 0 {
		id = -id
	}
	return int(id % 7)
}

// apiAcceptedGiftTypes is ChatFullInfo.accepted_gift_types.
func apiAcceptedGiftTypes(accepted bool) map[string]any {
	return map[string]any{
		"unlimited_gifts":      accepted,
		"limited_gifts":        accepted,
		"unique_gifts":         accepted,
		"premium_subscription": accepted,
		"gifts_from_channels":  accepted,
	}
}

// apiChatFullInfo is the Bot API ChatFullInfo of getChat (Client.cpp
// JsonChat with is_full). pinned_message is added by the caller.
func apiChatFullInfo(info domain.BotAPIChatFullInfo) map[string]any {
	var out map[string]any
	switch {
	case info.User != nil:
		u := *info.User
		out = map[string]any{
			"id":         u.ID,
			"type":       "private",
			"first_name": apiUserFirstName(u),
		}
		if u.LastName != "" {
			out["last_name"] = u.LastName
		}
		if u.Username != "" {
			out["username"] = u.Username
			out["active_usernames"] = []string{u.Username}
		}
		if info.Bio != "" {
			out["bio"] = info.Bio
		}
		if info.HasRestrictedVoiceAndVideo {
			out["has_restricted_voice_and_video_messages"] = true
		}
		if info.Birthday.IsSet() {
			birthdate := map[string]any{"day": info.Birthday.Day, "month": info.Birthday.Month}
			if info.Birthday.Year > 0 {
				birthdate["year"] = info.Birthday.Year
			}
			out["birthdate"] = birthdate
		}
		out["accent_color_id"] = apiAccentColorID(u.Color, u.ID)
		if u.Color.BackgroundEmojiID != 0 {
			out["background_custom_emoji_id"] = strconv.FormatInt(u.Color.BackgroundEmojiID, 10)
		}
		if u.ProfileColor.HasColor {
			out["profile_accent_color_id"] = u.ProfileColor.Color
		}
		if u.EmojiStatusDocumentID != 0 {
			out["emoji_status_custom_emoji_id"] = strconv.FormatInt(u.EmojiStatusDocumentID, 10)
			if u.EmojiStatusUntil > 0 {
				out["emoji_status_expiration_date"] = u.EmojiStatusUntil
			}
		}
		out["accepted_gift_types"] = apiAcceptedGiftTypes(!u.Bot)
	case info.Channel != nil:
		ch := *info.Channel
		out = apiChat(domain.Peer{Type: domain.PeerTypeChannel, ID: ch.ID}, nil, map[int64]domain.Channel{ch.ID: ch})
		broadcast := apiChannelIsBroadcast(ch)
		if ch.Username != "" {
			out["active_usernames"] = []string{ch.Username}
		}
		if ch.About != "" {
			out["description"] = ch.About
		}
		if info.InviteLink != "" {
			out["invite_link"] = info.InviteLink
		}
		if !broadcast {
			out["permissions"] = apiChatPermissions(ch.DefaultBannedRights)
			if ch.JoinToSend || ch.LinkedChatID == 0 {
				out["join_to_send_messages"] = true
			}
			if ch.JoinRequest {
				out["join_by_request"] = true
			}
			if ch.ParticipantsHidden {
				out["has_hidden_members"] = true
			}
			if !ch.PreHistoryHidden {
				out["has_visible_history"] = true
			}
		}
		if ch.AntiSpam {
			out["has_aggressive_anti_spam_enabled"] = true
		}
		if info.StickerSetName != "" { // wave4-misc
			out["sticker_set_name"] = info.StickerSetName
		}
		if info.CanSetStickerSet { // wave4-misc
			out["can_set_sticker_set"] = true
		}
		if info.GuardBot != nil { // wave5-joinq
			out["guard_bot"] = apiUser(*info.GuardBot)
		}
		if ch.SlowmodeSeconds > 0 {
			out["slow_mode_delay"] = ch.SlowmodeSeconds
		}
		if ch.BoostsUnrestrict > 0 {
			out["unrestrict_boost_count"] = ch.BoostsUnrestrict
		}
		if ch.NoForwards {
			out["has_protected_content"] = true
		}
		if info.LinkedChatID != 0 {
			out["linked_chat_id"] = info.LinkedChatID
		}
		if parent := info.ParentChannel; parent != nil { // wave4-content
			parentPeer := domain.Peer{Type: domain.PeerTypeChannel, ID: parent.ID}
			out["parent_chat"] = apiChat(parentPeer, nil, map[int64]domain.Channel{parent.ID: *parent})
		}
		out["accent_color_id"] = apiAccentColorID(domain.PeerColor{HasColor: ch.Color.HasColor, Color: ch.Color.Color}, ch.ID)
		if ch.Color.BackgroundEmojiID != 0 {
			out["background_custom_emoji_id"] = strconv.FormatInt(ch.Color.BackgroundEmojiID, 10)
		}
		if ch.ProfileColor.HasColor {
			out["profile_accent_color_id"] = ch.ProfileColor.Color
		}
		if ch.EmojiStatus.DocumentID != 0 {
			out["emoji_status_custom_emoji_id"] = strconv.FormatInt(ch.EmojiStatus.DocumentID, 10)
			if ch.EmojiStatus.Until > 0 {
				out["emoji_status_expiration_date"] = ch.EmojiStatus.Until
			}
		}
		out["accepted_gift_types"] = apiAcceptedGiftTypes(broadcast)
		if broadcast { // wave3-paidmedia
			out["can_send_paid_media"] = true
		}
	default:
		out = map[string]any{"id": info.Peer.ID, "type": "private"}
	}
	if info.Photo != nil {
		if photo := apiChatPhoto(*info.Photo); photo != nil {
			out["photo"] = photo
		}
	}
	if info.MessageAutoDeleteTime > 0 {
		out["message_auto_delete_time"] = info.MessageAutoDeleteTime
	}
	out["max_reaction_count"] = info.MaxReactionCount
	return out
}
