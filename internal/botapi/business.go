package botapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 4 "business" (wave4-business): Telegram Business connected
// bots.
//
// Methods that take an optional business_connection_id (sendMessage and the
// other send methods, sendChatAction, the edits, pin/unpin) are run through
// businessPrelude: it reads the parameters once, checks the connection
// (the bot's own and enabled) and puts it in the request context; the method
// itself then runs unchanged and the gateway acts as the business account.
// Methods this server does not run through a connection keep refusing a
// business_connection_id. The business-only methods are served here.

// BusinessGatewayService is the gateway surface of business connections.
type BusinessGatewayService interface {
	BotAPIBusinessConnection(ctx context.Context, botID int64, connectionID string) (domain.BotAPIBusinessConnectionView, error)
	BotAPIBusinessConnectionForAction(ctx context.Context, botID int64, connectionID string) (domain.BusinessBotConnection, error)
	BotAPIBusinessMessageContext(ctx context.Context, botID int64, msg domain.Message) (domain.UpdateEvent, error)
	BotAPIReadBusinessMessage(ctx context.Context, botID int64, connectionID string, chatID int64, messageID int) (bool, error)
	BotAPIDeleteBusinessMessages(ctx context.Context, botID int64, connectionID string, messageIDs []int) (bool, error)
	BotAPISetBusinessAccountName(ctx context.Context, botID int64, connectionID, firstName, lastName string) (bool, error)
	BotAPISetBusinessAccountUsername(ctx context.Context, botID int64, connectionID, username string) (bool, error)
	BotAPISetBusinessAccountBio(ctx context.Context, botID int64, connectionID, bio string) (bool, error)
	BotAPISetBusinessAccountProfilePhoto(ctx context.Context, botID int64, connectionID string, animated bool, data []byte, mainFrameTimestamp float64, isPublic bool) (bool, error)
	BotAPIRemoveBusinessAccountProfilePhoto(ctx context.Context, botID int64, connectionID string, isPublic bool) (bool, error)
	BotAPISetBusinessAccountGiftSettings(ctx context.Context, botID int64, connectionID string, showGiftButton bool, accepted domain.BotAPIAcceptedGiftTypes) (bool, error)
}

// apiBusinessErrorTexts are the texts of the business errors.
var apiBusinessErrorTexts = map[string]apiErrorText{
	"BUSINESS_CONNECTION_ID_EMPTY":   {0, "parameter \"business_connection_id\" is required"},
	"BOTAPI_ACCEPTED_GIFT_TYPES":     {0, "can't parse AcceptedGiftTypes JSON object"},
	"BOTAPI_STORY_CONTENT_INVALID":   {0, "can't parse InputStoryContent JSON object"},
	"BOTAPI_STORY_AREAS_UNSUPPORTED": {0, "story areas are not supported"},
}

// apiBusinessPassThroughErrors are MTProto errors a business method can
// return; the Bot API passes them through as they are.
var apiBusinessPassThroughErrors = []string{
	"BOT_ACCESS_FORBIDDEN", "BUSINESS_PEER_INVALID", "BUSINESS_PEER_USAGE_MISSING",
	"STARGIFT_INVALID", "STORY_ID_INVALID", "STORY_PERIOD_INVALID", "STARS_FORM_AMOUNT_MISMATCH",
	"FIRSTNAME_INVALID", "LASTNAME_INVALID", "USERNAME_OCCUPIED", "USERNAME_INVALID",
	"USERNAME_PURCHASE_AVAILABLE", "ABOUT_TOO_LONG", "PHOTO_INVALID", "LIMIT_INVALID",
}

func init() {
	for _, marker := range apiBusinessPassThroughErrors {
		if _, exists := apiErrorTexts[marker]; !exists {
			apiErrorTexts[marker] = apiErrorText{0, marker}
		}
	}
	for marker, entry := range apiBusinessErrorTexts {
		if _, exists := apiErrorTexts[marker]; !exists {
			apiErrorTexts[marker] = entry
		}
	}
}

// businessCapableMethods take an optional business_connection_id and are run
// as the business account by the gateway.
var businessCapableMethods = map[string]bool{
	"sendmessage": true, "sendphoto": true, "sendaudio": true, "senddocument": true,
	"sendvideo": true, "sendanimation": true, "sendvoice": true, "sendvideonote": true,
	"sendsticker": true, "sendlocation": true, "sendvenue": true, "sendcontact": true,
	"senddice": true, "sendmediagroup": true, "sendchataction": true,
	"editmessagetext": true, "editmessagecaption": true, "editmessagemedia": true,
	"editmessagereplymarkup": true, "pinchatmessage": true, "unpinchatmessage": true,
}

// businessOnlyMethods take a required business_connection_id that their own
// handler (in another area) reads: the prelude checks the connection and
// puts it in the context but leaves the parameter in place.
var businessOnlyMethods = map[string]bool{"sendchecklist": true, "editmessagechecklist": true}

type businessRequestCacheKey struct{}

// businessRequestCache keeps the parameters businessPrelude read, so the
// method reads the same ones (the body can be read only once).
type businessRequestCache struct {
	values map[string]string
	files  map[string]uploadedFile
	err    error
}

func (c *businessRequestCache) copy() (map[string]string, map[string]uploadedFile, error) {
	if c.err != nil {
		return nil, nil, c.err
	}
	values := make(map[string]string, len(c.values))
	for k, v := range c.values {
		values[k] = v
	}
	return values, c.files, nil
}

// cachedRequestValues returns the parameters businessPrelude already read.
func cachedRequestValues(r *http.Request) (*businessRequestCache, bool) {
	cache, ok := r.Context().Value(businessRequestCacheKey{}).(*businessRequestCache)
	return cache, ok
}

func (h *handler) businessGateway(w http.ResponseWriter) (BusinessGatewayService, bool) {
	gateway, ok := h.gateway.(BusinessGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

// dispatchBusiness serves the business-only methods and runs the prelude of
// the business-capable ones. It returns the request to continue with and
// whether the method was fully handled.
func (h *handler) dispatchBusiness(w http.ResponseWriter, r *http.Request, botID int64, method string) (*http.Request, bool) {
	switch method {
	case "getbusinessconnection":
		h.getBusinessConnection(w, r, botID)
	case "readbusinessmessage":
		h.readBusinessMessage(w, r, botID)
	case "deletebusinessmessages":
		h.deleteBusinessMessages(w, r, botID)
	case "setbusinessaccountname", "setbusinessaccountusername", "setbusinessaccountbio",
		"setbusinessaccountprofilephoto", "removebusinessaccountprofilephoto", "setbusinessaccountgiftsettings":
		h.businessProfileMethod(w, r, botID, method)
	default:
		if h.dispatchBusinessAssets(w, r, botID, method) {
			return r, true
		}
		if businessCapableMethods[method] || businessOnlyMethods[method] {
			return h.businessPrelude(w, r, botID, !businessOnlyMethods[method])
		}
		return r, false
	}
	return r, true
}

// businessPrelude reads the parameters of a business-capable method. With a
// business_connection_id it checks the connection and marks the context.
func (h *handler) businessPrelude(w http.ResponseWriter, r *http.Request, botID int64, stripID bool) (*http.Request, bool) {
	if _, cached := cachedRequestValues(r); cached {
		return r, false
	}
	values, files, err := requestValuesWithFiles(r)
	cache := &businessRequestCache{values: values, files: files, err: err}
	ctx := context.WithValue(r.Context(), businessRequestCacheKey{}, cache)
	if err == nil {
		if id := strings.TrimSpace(values["business_connection_id"]); id != "" {
			gateway, ok := h.gateway.(BusinessGatewayService)
			if !ok {
				writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
				return r, true
			}
			conn, err := gateway.BotAPIBusinessConnectionForAction(r.Context(), botID, id)
			if err != nil {
				writeGatewayError(w, err)
				return r, true
			}
			if stripID {
				delete(cache.values, "business_connection_id")
			}
			ctx = domain.WithBotAPIBusinessConnection(ctx, conn)
		}
	}
	return r.WithContext(ctx), false
}

// apiBusinessResultMessage is the Message a business send or edit answers
// with: the business account as sender, business_connection_id, and
// sender_business_bot.
func (h *handler) apiBusinessResultMessage(ctx context.Context, botID int64, msg domain.Message, users []domain.User) map[string]any {
	gateway, ok := h.gateway.(BusinessGatewayService)
	if !ok {
		return apiMessage(msg, users)
	}
	event, err := gateway.BotAPIBusinessMessageContext(ctx, botID, msg)
	if err != nil || event.BotAPIEvent == nil || event.BotAPIEvent.Business == nil {
		return apiMessage(msg, users)
	}
	merged := append([]domain.User(nil), users...)
	for _, u := range event.Users {
		if !apiUsersContain(merged, u.ID) {
			merged = append(merged, u)
		}
	}
	return apiBusinessMessage(msg, event.BotAPIReplyTo, event.BotAPIEvent.Business, merged, event.Channels)
}

// apiBusinessMessage projects a message of a business account's chat.
func apiBusinessMessage(msg domain.Message, reply *domain.Message, b *domain.BotAPIBusinessEvent, users []domain.User, channels []domain.Channel) map[string]any {
	byID := make(map[int64]domain.User, len(users))
	for _, u := range users {
		byID[u.ID] = u
	}
	out := apiMessageWithReply(msg, reply, users, channels)
	sender := msg.From.ID
	if msg.From.Type != domain.PeerTypeUser || sender == 0 {
		sender = msg.Peer.ID
		if msg.Out {
			sender = b.OwnerUserID
		}
	}
	out["from"] = apiUser(apiKnownUser(byID, sender))
	out["business_connection_id"] = b.ConnectionID
	if b.SentByBot {
		bot := apiKnownUser(byID, b.BotUserID)
		bot.Bot = true
		out["sender_business_bot"] = apiUser(bot)
	}
	return out
}

// apiBusinessBotRights is the Bot API BusinessBotRights: only granted rights.
func apiBusinessBotRights(rights domain.BusinessBotRights) map[string]any {
	out := map[string]any{}
	for key, granted := range map[string]bool{
		"can_reply":                      rights.Reply,
		"can_read_messages":              rights.ReadMessages,
		"can_delete_sent_messages":       rights.DeleteSentMessages,
		"can_delete_all_messages":        rights.DeleteReceivedMessages,
		"can_edit_name":                  rights.EditName,
		"can_edit_bio":                   rights.EditBio,
		"can_edit_profile_photo":         rights.EditProfilePhoto,
		"can_edit_username":              rights.EditUsername,
		"can_change_gift_settings":       rights.ChangeGiftSettings,
		"can_view_gifts_and_stars":       rights.ViewGifts,
		"can_convert_gifts_to_stars":     rights.SellGifts,
		"can_transfer_and_upgrade_gifts": rights.TransferAndUpgradeGifts,
		"can_transfer_stars":             rights.TransferStars,
		"can_manage_stories":             rights.ManageStories,
	} {
		if granted {
			out[key] = true
		}
	}
	return out
}

// apiBusinessConnection is the Bot API BusinessConnection.
func apiBusinessConnection(id string, owner domain.User, date int, rights domain.BusinessBotRights, enabled bool) map[string]any {
	out := map[string]any{
		"id":           id,
		"user":         apiUser(owner),
		"user_chat_id": owner.ID,
		"date":         date,
		"is_enabled":   enabled,
	}
	if enabled {
		out["rights"] = apiBusinessBotRights(rights)
	}
	return out
}

// apiBusinessEventUpdate projects the four business update kinds.
func apiBusinessEventUpdate(event domain.UpdateEvent, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	payload := event.BotAPIEvent
	b := payload.Business
	switch event.BotAPIEventKind {
	case domain.BotAPIUpdateBusinessConnection:
		return apiBusinessConnection(b.ConnectionID, apiKnownUser(users, b.OwnerUserID), b.ConnectionDate, b.Rights, b.Enabled)
	case domain.BotAPIUpdateBusinessMessage, domain.BotAPIUpdateEditedBusinessMessage:
		if event.Message.ID != b.MessageID || event.Message.Peer != payload.Chat {
			return nil
		}
		return apiBusinessMessage(event.Message, event.BotAPIReplyTo, b, event.Users, event.Channels)
	case domain.BotAPIUpdateDeletedBusinessMessages:
		return map[string]any{
			"business_connection_id": b.ConnectionID,
			"chat":                   apiChat(payload.Chat, users, channels),
			"message_ids":            b.MessageIDs,
		}
	}
	return nil
}

func businessConnectionIDParam(w http.ResponseWriter, values map[string]string) (string, bool) {
	id := strings.TrimSpace(values["business_connection_id"])
	if id == "" {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_ID_EMPTY")
		return "", false
	}
	return id, true
}

func (h *handler) getBusinessConnection(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.businessGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	id, ok := businessConnectionIDParam(w, values)
	if !ok {
		return
	}
	view, err := gateway.BotAPIBusinessConnection(r.Context(), botID, id)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	conn := view.Connection
	writeAPIOK(w, apiBusinessConnection(conn.ID, view.Owner, conn.Date, conn.Rights, view.IsEnabled))
}

func (h *handler) readBusinessMessage(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.businessGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	id, ok := businessConnectionIDParam(w, values)
	if !ok {
		return
	}
	chatID, ok := parsePositiveOrNegativeID(values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	messageID := apiInt(values["message_id"], 0)
	if messageID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return
	}
	done, err := gateway.BotAPIReadBusinessMessage(r.Context(), botID, id, chatID, messageID)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, done)
}

func (h *handler) deleteBusinessMessages(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.businessGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	id, ok := businessConnectionIDParam(w, values)
	if !ok {
		return
	}
	ids, err := botAPIMessageIDs(values["message_ids"], domain.MaxBusinessDeleteMessageIDs)
	if err != nil || len(ids) == 0 {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_IDS_INVALID")
		return
	}
	done, err := gateway.BotAPIDeleteBusinessMessages(r.Context(), botID, id, ids)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, done)
}

func (h *handler) businessProfileMethod(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.businessGateway(w)
	if !ok {
		return
	}
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	id, ok := businessConnectionIDParam(w, values)
	if !ok {
		return
	}
	ctx := r.Context()
	var done bool
	switch method {
	case "setbusinessaccountname":
		done, err = gateway.BotAPISetBusinessAccountName(ctx, botID, id, values["first_name"], values["last_name"])
	case "setbusinessaccountusername":
		done, err = gateway.BotAPISetBusinessAccountUsername(ctx, botID, id, values["username"])
	case "setbusinessaccountbio":
		done, err = gateway.BotAPISetBusinessAccountBio(ctx, botID, id, values["bio"])
	case "setbusinessaccountprofilephoto":
		animated, data, timestamp, perr := profilePhotoFromAPI(values["photo"], files)
		if perr != nil {
			writeAPIError(w, http.StatusBadRequest, perr.Error())
			return
		}
		done, err = gateway.BotAPISetBusinessAccountProfilePhoto(ctx, botID, id, animated, data, timestamp, apiBool(values["is_public"]))
	case "removebusinessaccountprofilephoto":
		done, err = gateway.BotAPIRemoveBusinessAccountProfilePhoto(ctx, botID, id, apiBool(values["is_public"]))
	case "setbusinessaccountgiftsettings":
		accepted, perr := acceptedGiftTypesFromAPI(values["accepted_gift_types"])
		if perr != nil {
			writeAPIError(w, http.StatusBadRequest, perr.Error())
			return
		}
		done, err = gateway.BotAPISetBusinessAccountGiftSettings(ctx, botID, id, apiBool(values["show_gift_button"]), accepted)
	}
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, done)
}

// acceptedGiftTypesFromAPI parses the Bot API AcceptedGiftTypes object.
func acceptedGiftTypesFromAPI(raw string) (domain.BotAPIAcceptedGiftTypes, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.BotAPIAcceptedGiftTypes{}, errors.New("BOTAPI_ACCEPTED_GIFT_TYPES")
	}
	var in struct {
		UnlimitedGifts      *bool `json:"unlimited_gifts"`
		LimitedGifts        *bool `json:"limited_gifts"`
		UniqueGifts         *bool `json:"unique_gifts"`
		PremiumSubscription *bool `json:"premium_subscription"`
		GiftsFromChannels   *bool `json:"gifts_from_channels"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return domain.BotAPIAcceptedGiftTypes{}, errors.New("BOTAPI_ACCEPTED_GIFT_TYPES")
	}
	flag := func(v *bool) bool { return v != nil && *v }
	return domain.BotAPIAcceptedGiftTypes{
		UnlimitedGifts: flag(in.UnlimitedGifts), LimitedGifts: flag(in.LimitedGifts), UniqueGifts: flag(in.UniqueGifts),
		PremiumSubscription: flag(in.PremiumSubscription), GiftsFromChannels: flag(in.GiftsFromChannels),
	}, nil
}
