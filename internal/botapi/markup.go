package botapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Reply markup parsing follows tdlib/telegram-bot-api Client.cpp
// (get_reply_markup, get_keyboard_button, get_keyboard_button_type,
// get_inline_keyboard_button, get_inline_keyboard_button_type):
//
//   - unknown fields are ignored (telegraf adds "hide": false to every
//     button it builds);
//   - optional booleans that are false or null mean "not set";
//   - a button's type is the first field that matches in TDLib's order, so a
//     button carrying several type fields is not an error;
//   - for the markup itself keyboard > inline_keyboard > remove_keyboard >
//     force_reply, and a markup with none of them set means "no markup";
//   - empty rows are dropped.
//
// Only what Telegram validates is validated here; limits on rows, button
// counts, URLs and callback data stay in domain.ValidateReplyMarkup.

var (
	errButtonInvalid     = errors.New("BUTTON_INVALID")
	errButtonTypeInvalid = errors.New("BUTTON_TYPE_INVALID")
	errButtonDataInvalid = errors.New("BUTTON_DATA_INVALID")
)

func replyMarkupFromAPI(raw json.RawMessage) (*domain.MessageReplyMarkup, error) {
	return parseReplyMarkupFromAPI(raw, false)
}

// invoiceReplyMarkupFromAPI also accepts the "pay" button, which Telegram
// allows only on invoice messages (as the first button of the first row).
func invoiceReplyMarkupFromAPI(raw json.RawMessage) (*domain.MessageReplyMarkup, error) {
	return parseReplyMarkupFromAPI(raw, true)
}

func inlineReplyMarkupFromAPI(raw json.RawMessage) (*domain.MessageReplyMarkup, error) {
	markup, err := replyMarkupFromAPI(raw)
	if err != nil || markup == nil {
		return markup, err
	}
	if markup.Kind() != domain.MessageReplyMarkupInline {
		return nil, errButtonInvalid
	}
	return markup, nil
}

func parseReplyMarkupFromAPI(raw json.RawMessage, allowBuy bool) (*domain.MessageReplyMarkup, error) {
	if len(bytes.TrimSpace(raw)) == 0 || isJSONNull(raw) {
		return nil, nil
	}
	obj, ok := markupObjectFrom(raw)
	if !ok {
		return nil, errButtonInvalid
	}
	keyboard, err := markupRows(obj, "keyboard", replyKeyboardButtonFromAPI)
	if err != nil {
		return nil, err
	}
	inline, err := markupRows(obj, "inline_keyboard", func(raw json.RawMessage) (domain.MarkupButton, error) {
		return inlineKeyboardButtonFromAPI(raw, allowBuy)
	})
	if err != nil {
		return nil, err
	}
	hideKeyboard, err := obj.optBool("hide_keyboard")
	if err != nil {
		return nil, err
	}
	removeKeyboard, err := obj.optBool("remove_keyboard")
	if err != nil {
		return nil, err
	}
	personal, err := obj.optBool("personal_keyboard")
	if err != nil {
		return nil, err
	}
	selective, err := obj.optBool("selective")
	if err != nil {
		return nil, err
	}
	forceReplyKeyboard, err := obj.optBool("force_reply_keyboard")
	if err != nil {
		return nil, err
	}
	forceReply, err := obj.optBool("force_reply")
	if err != nil {
		return nil, err
	}
	placeholder, err := obj.optString("input_field_placeholder")
	if err != nil {
		return nil, err
	}
	selective = selective || personal

	var out *domain.MessageReplyMarkup
	switch {
	case len(keyboard) > 0:
		resize, err := obj.optBool("resize_keyboard")
		if err != nil {
			return nil, err
		}
		oneTime, err := obj.optBool("one_time_keyboard")
		if err != nil {
			return nil, err
		}
		persistent, err := obj.optBool("is_persistent")
		if err != nil {
			return nil, err
		}
		out = &domain.MessageReplyMarkup{
			Type: domain.MessageReplyMarkupKeyboard, Keyboard: keyboard,
			Resize: resize, SingleUse: oneTime, Selective: selective, Persistent: persistent, Placeholder: placeholder,
		}
	case len(inline) > 0:
		out = &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupInline, Inline: inline}
	case hideKeyboard || removeKeyboard:
		out = &domain.MessageReplyMarkup{Type: domain.MessageReplyMarkupHide, Selective: selective}
	case forceReply || forceReplyKeyboard:
		out = &domain.MessageReplyMarkup{
			Type: domain.MessageReplyMarkupForceReply, SingleUse: true, Selective: selective, Placeholder: placeholder,
		}
	default:
		return nil, nil
	}
	if err := domain.ValidateReplyMarkup(out); err != nil {
		return nil, replyMarkupErrFromDomain(err)
	}
	if out.IsZero() {
		return nil, nil
	}
	return out, nil
}

func markupRows(obj markupObject, name string, parse func(json.RawMessage) (domain.MarkupButton, error)) ([][]domain.MarkupButton, error) {
	rawRows, err := obj.optArray(name)
	if err != nil || len(rawRows) == 0 {
		return nil, err
	}
	rows := make([][]domain.MarkupButton, 0, len(rawRows))
	for _, rawRow := range rawRows {
		var buttons []json.RawMessage
		if err := json.Unmarshal(rawRow, &buttons); err != nil || isJSONNull(rawRow) {
			return nil, errButtonInvalid
		}
		row := make([]domain.MarkupButton, 0, len(buttons))
		for _, rawButton := range buttons {
			button, err := parse(rawButton)
			if err != nil {
				return nil, err
			}
			row = append(row, button)
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// replyKeyboardButtonFromAPI mirrors Client.cpp get_keyboard_button and
// get_keyboard_button_type.
func replyKeyboardButtonFromAPI(raw json.RawMessage) (domain.MarkupButton, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil || text == "" {
			return domain.MarkupButton{}, errButtonInvalid
		}
		return domain.MarkupButton{Type: domain.MarkupButtonText, Text: text}, nil
	}
	obj, ok := markupObjectFrom(raw)
	if !ok {
		return domain.MarkupButton{}, errButtonInvalid
	}
	text, err := obj.requiredString("text")
	if err != nil || text == "" {
		return domain.MarkupButton{}, errButtonInvalid
	}
	style, icon, err := markupButtonDecorationFromAPI(obj)
	if err != nil {
		return domain.MarkupButton{}, err
	}
	item := domain.MarkupButton{Type: domain.MarkupButtonText, Text: text, Style: style, IconCustomEmojiID: icon}

	requestPhoneNumber, err := obj.optBool("request_phone_number")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	requestContact, err := obj.optBool("request_contact")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	if requestPhoneNumber || requestContact {
		item.Type = domain.MarkupButtonRequestPhone
		return item, nil
	}
	requestLocation, err := obj.optBool("request_location")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	if requestLocation {
		item.Type = domain.MarkupButtonRequestLocation
		return item, nil
	}
	if obj.has("request_poll") {
		poll, err := obj.requiredObject("request_poll")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		pollType, err := poll.optString("type")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type = domain.MarkupButtonRequestPoll
		// Any other value means "regular or quiz" in TDLib.
		if pollType == "quiz" || pollType == "regular" {
			item.PollType = pollType
		}
		return item, nil
	}
	if obj.has("web_app") {
		app, err := obj.requiredObject("web_app")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		appURL, err := app.requiredString("url")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.URL = domain.MarkupButtonSimpleWebView, appURL
		return item, nil
	}
	if obj.has("request_users") || obj.has("request_user") {
		name := "request_users"
		if !obj.has(name) {
			name = "request_user"
		}
		request, err := obj.requiredObject(name)
		if err != nil {
			return domain.MarkupButton{}, err
		}
		requestID, err := request.requiredInt("request_id")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		filter := &domain.BotRequestPeerFilter{}
		if filter.UserIsBot, err = request.optBool("user_is_bot"); err != nil {
			return domain.MarkupButton{}, err
		}
		filter.UserIsBotSet = request.has("user_is_bot")
		if filter.UserIsPremium, err = request.optBool("user_is_premium"); err != nil {
			return domain.MarkupButton{}, err
		}
		filter.UserIsPremiumSet = request.has("user_is_premium")
		maxQuantity := int64(1)
		if request.has("max_quantity") {
			if maxQuantity, err = request.requiredInt("max_quantity"); err != nil {
				return domain.MarkupButton{}, err
			}
		}
		item.Type, item.ButtonID, item.RequestPeerType = domain.MarkupButtonRequestPeer, int(requestID), "user"
		item.MaxQuantity = int(maxQuantity)
		if item.NameRequested, err = request.optBool("request_name"); err != nil {
			return domain.MarkupButton{}, err
		}
		if item.UsernameRequested, err = request.optBool("request_username"); err != nil {
			return domain.MarkupButton{}, err
		}
		if item.PhotoRequested, err = request.optBool("request_photo"); err != nil {
			return domain.MarkupButton{}, err
		}
		item.RequestPeerFilter = filter
		return item, nil
	}
	if obj.has("request_chat") {
		request, err := obj.requiredObject("request_chat")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		requestID, err := request.requiredInt("request_id")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		var rights struct {
			UserAdministratorRights *apiChatAdministratorRights `json:"user_administrator_rights"`
			BotAdministratorRights  *apiChatAdministratorRights `json:"bot_administrator_rights"`
		}
		if err := json.Unmarshal(request.raw(), &rights); err != nil {
			return domain.MarkupButton{}, errButtonInvalid
		}
		bools := map[string]bool{}
		for _, name := range []string{"chat_is_channel", "chat_is_forum", "chat_has_username", "chat_is_created", "bot_is_member", "request_title", "request_username", "request_photo"} {
			value, err := request.optBool(name)
			if err != nil {
				return domain.MarkupButton{}, err
			}
			bools[name] = value
		}
		filter := &domain.BotRequestPeerFilter{
			ChatIsCreated: bools["chat_is_created"], BotIsMember: bools["bot_is_member"],
			UserAdminRights: domainRequestAdminRights(rights.UserAdministratorRights),
			BotAdminRights:  domainRequestAdminRights(rights.BotAdministratorRights),
		}
		if request.has("chat_is_forum") {
			filter.ChatIsForumSet, filter.ChatIsForum = true, bools["chat_is_forum"]
		}
		if request.has("chat_has_username") {
			filter.ChatHasUsernameSet, filter.ChatHasUsername = true, bools["chat_has_username"]
		}
		item.Type, item.ButtonID, item.RequestPeerType = domain.MarkupButtonRequestPeer, int(requestID), "chat"
		if bools["chat_is_channel"] {
			item.RequestPeerType = "broadcast"
		}
		item.MaxQuantity = 1
		item.NameRequested, item.UsernameRequested, item.PhotoRequested = bools["request_title"], bools["request_username"], bools["request_photo"]
		item.RequestPeerFilter = filter
		return item, nil
	}
	if obj.has("request_managed_bot") {
		// Managed bots do not exist on this server.
		return domain.MarkupButton{}, errButtonTypeInvalid
	}
	return item, nil
}

// inlineKeyboardButtonFromAPI mirrors Client.cpp get_inline_keyboard_button
// and get_inline_keyboard_button_type.
func inlineKeyboardButtonFromAPI(raw json.RawMessage, allowBuy bool) (domain.MarkupButton, error) {
	obj, ok := markupObjectFrom(raw)
	if !ok {
		return domain.MarkupButton{}, errButtonInvalid
	}
	text, err := obj.requiredString("text")
	if err != nil {
		return domain.MarkupButton{}, errButtonInvalid
	}
	style, icon, err := markupButtonDecorationFromAPI(obj)
	if err != nil {
		return domain.MarkupButton{}, err
	}
	item := domain.MarkupButton{Text: text, Style: style, IconCustomEmojiID: icon}

	buttonURL, err := obj.optString("url")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	if buttonURL != "" {
		item.Type, item.URL = domain.MarkupButtonURL, buttonURL
		return item, nil
	}
	callbackData, err := obj.optString("callback_data")
	if err != nil {
		return domain.MarkupButton{}, err
	}
	if callbackData != "" {
		if len(callbackData) > domain.MaxCallbackDataLen {
			return domain.MarkupButton{}, errButtonDataInvalid
		}
		item.Type, item.Data = domain.MarkupButtonCallback, []byte(callbackData)
		return item, nil
	}
	if obj.has("callback_game") {
		// wave3-games: valid only as the first button of a game message;
		// the send path checks where it stands.
		item.Type = domain.MarkupButtonGame
		return item, nil
	}
	if obj.has("pay") {
		if !allowBuy {
			// Telegram allows the pay button only on invoice messages.
			return domain.MarkupButton{}, errButtonTypeInvalid
		}
		item.Type = domain.MarkupButtonBuy
		return item, nil
	}
	if obj.has("switch_inline_query") {
		query, err := obj.requiredString("switch_inline_query")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.Query = domain.MarkupButtonSwitchInline, query
		return item, nil
	}
	if obj.has("switch_inline_query_chosen_chat") {
		chosen, err := obj.requiredObject("switch_inline_query_chosen_chat")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		query, err := chosen.optString("query")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.Query = domain.MarkupButtonSwitchInline, query
		for _, allow := range []struct {
			name  string
			types []string
		}{
			{"allow_user_chats", []string{store.InlineQueryPeerTypePM}},
			{"allow_bot_chats", []string{store.InlineQueryPeerTypeBotPM}},
			{"allow_group_chats", []string{store.InlineQueryPeerTypeChat, store.InlineQueryPeerTypeMegagroup}},
			{"allow_channel_chats", []string{store.InlineQueryPeerTypeBroadcast}},
		} {
			allowed, err := chosen.optBool(allow.name)
			if err != nil {
				return domain.MarkupButton{}, err
			}
			if allowed {
				item.PeerTypes = append(item.PeerTypes, allow.types...)
			}
		}
		return item, nil
	}
	if obj.has("switch_inline_query_current_chat") {
		query, err := obj.requiredString("switch_inline_query_current_chat")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.Query, item.SamePeer = domain.MarkupButtonSwitchInline, query, true
		return item, nil
	}
	if obj.has("login_url") {
		login, err := obj.requiredObject("login_url")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		loginURL, err := login.requiredString("url")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		botUsername, err := login.optString("bot_username")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		writeAccess, err := login.optBool("request_write_access")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		forwardText, err := login.optString("forward_text")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.URL, item.ForwardText = domain.MarkupButtonLoginURL, loginURL, forwardText
		item.LoginBotUsername, item.RequestWriteAccess = botUsername, writeAccess
		return item, nil
	}
	if obj.has("web_app") {
		app, err := obj.requiredObject("web_app")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		appURL, err := app.requiredString("url")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.URL = domain.MarkupButtonWebView, appURL
		return item, nil
	}
	if obj.has("copy_text") {
		copyText, err := obj.requiredObject("copy_text")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		copied, err := copyText.requiredString("text")
		if err != nil {
			return domain.MarkupButton{}, err
		}
		item.Type, item.CopyText = domain.MarkupButtonCopy, copied
		return item, nil
	}
	// "disabled" buttons and plain text buttons are not supported in inline
	// keyboards ("Text buttons are not allowed in the inline keyboard").
	return domain.MarkupButton{}, errButtonTypeInvalid
}

// markupButtonDecorationFromAPI mirrors Client.cpp get_button_style: the
// style is case-insensitive and "default" means no style.
func markupButtonDecorationFromAPI(obj markupObject) (domain.MarkupButtonStyle, int64, error) {
	rawStyle, err := obj.optString("style")
	if err != nil {
		return "", 0, err
	}
	style := domain.MarkupButtonStyle(strings.ToLower(strings.TrimSpace(rawStyle)))
	switch style {
	case "default":
		style = ""
	case "", domain.MarkupButtonStylePrimary, domain.MarkupButtonStyleDanger, domain.MarkupButtonStyleSuccess:
	default:
		return "", 0, errButtonInvalid
	}
	rawIcon, err := obj.optString("icon_custom_emoji_id")
	if err != nil {
		return "", 0, err
	}
	rawIcon = strings.TrimSpace(rawIcon)
	if rawIcon == "" {
		return style, 0, nil
	}
	icon, err := strconv.ParseInt(rawIcon, 10, 64)
	if err != nil || icon < 0 {
		return "", 0, errButtonInvalid
	}
	return style, icon, nil
}

// markupObject is a decoded JSON object whose fields are read the way TDLib's
// JsonObject getters read them; a null field counts as absent.
type markupObject map[string]json.RawMessage

func markupObjectFrom(raw []byte) (markupObject, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var obj markupObject
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, false
	}
	if obj == nil {
		obj = markupObject{}
	}
	return obj, true
}

func isJSONNull(raw []byte) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

func (o markupObject) raw() []byte {
	out, _ := json.Marshal(map[string]json.RawMessage(o))
	return out
}

func (o markupObject) has(name string) bool {
	raw, ok := o[name]
	return ok && !isJSONNull(raw)
}

// optBool is get_optional_bool_field: absent, null and false are all false.
func (o markupObject) optBool(name string) (bool, error) {
	if !o.has(name) {
		return false, nil
	}
	var value bool
	if err := json.Unmarshal(o[name], &value); err != nil {
		return false, errButtonInvalid
	}
	return value, nil
}

// optString is get_optional_string_field: a string, or a number taken as its
// literal text.
func (o markupObject) optString(name string) (string, error) {
	if !o.has(name) {
		return "", nil
	}
	raw := bytes.TrimSpace(o[name])
	if raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", errButtonInvalid
		}
		return value, nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return "", errButtonInvalid
	}
	return number.String(), nil
}

func (o markupObject) requiredString(name string) (string, error) {
	if !o.has(name) {
		return "", errButtonInvalid
	}
	return o.optString(name)
}

// requiredInt is get_required_int_field: a 32-bit number or a numeric string.
func (o markupObject) requiredInt(name string) (int64, error) {
	text, err := o.requiredString(name)
	if err != nil {
		return 0, err
	}
	value, err := strconv.ParseInt(strings.TrimSpace(text), 10, 32)
	if err != nil {
		return 0, errButtonInvalid
	}
	return value, nil
}

func (o markupObject) requiredObject(name string) (markupObject, error) {
	if !o.has(name) {
		return nil, errButtonInvalid
	}
	obj, ok := markupObjectFrom(o[name])
	if !ok {
		return nil, errButtonInvalid
	}
	return obj, nil
}

func (o markupObject) optArray(name string) ([]json.RawMessage, error) {
	if !o.has(name) {
		return nil, nil
	}
	var out []json.RawMessage
	if err := json.Unmarshal(o[name], &out); err != nil {
		return nil, errButtonInvalid
	}
	return out, nil
}
