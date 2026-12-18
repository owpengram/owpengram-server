package botapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Shared parsing of the parameters every Bot API send method accepts. The
// rules follow tdlib/telegram-bot-api Client.cpp (do_send_message,
// get_reply_parameters, get_link_preview_options,
// get_ephemeral_message_parameters, get_forum_topic_id).

// parseSendOptions reads disable_notification, protect_content,
// message_thread_id, message_effect_id, reply_parameters (or the legacy
// reply_to_message_id / allow_sending_without_reply), link_preview_options (or
// the legacy disable_web_page_preview), show_caption_above_media and
// has_spoiler.
//
// Accepted and ignored, as Telegram does in chats where they do not apply:
// direct_messages_topic_id (only channel direct-messages chats have topics,
// and this server has none) and allow_paid_broadcast (it only lifts flood
// limits, which the gateway does not impose). Refused, because honouring them
// silently would do something else than the bot asked: business_connection_id
// (the message would come from the bot instead of the business account) and a
// non-empty suggested_post_parameters.
func parseSendOptions(values map[string]string) (domain.BotAPISendOptions, error) {
	var opts domain.BotAPISendOptions
	if strings.TrimSpace(values["business_connection_id"]) != "" {
		return opts, errors.New("BUSINESS_CONNECTION_INVALID")
	}
	if !jsonObjectEmpty(values["suggested_post_parameters"]) {
		return opts, errors.New("SUGGESTED_POST_UNSUPPORTED")
	}
	opts.Silent = apiBool(values["disable_notification"])
	opts.NoForwards = apiBool(values["protect_content"])
	opts.InvertMedia = apiBool(values["show_caption_above_media"])
	opts.Spoiler = apiBool(values["has_spoiler"])
	opts.TopMessageID = botAPIForumTopicID(values["message_thread_id"])
	effectID, err := apiInt64(values["message_effect_id"])
	if err != nil {
		return opts, errors.New("EFFECT_ID_INVALID")
	}
	opts.EffectID = effectID
	reply, ephemeralReplyID, err := parseReplyParameters(values)
	if err != nil {
		return opts, err
	}
	if ephemeralReplyID != 0 {
		// A reply to an ephemeral message is itself ephemeral and needs a
		// receiver; it can never become a public message.
		return opts, errors.New("USER_ID_INVALID")
	}
	opts.Reply = reply
	if opts.LinkPreview, err = parseLinkPreviewOptions(values); err != nil {
		return opts, err
	}
	return opts, nil
}

// botAPIForumTopicID mirrors Client::get_forum_topic_id: a missing, negative
// or malformed message_thread_id means "no thread".
func botAPIForumTopicID(raw string) int {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 32)
	if err != nil || value <= 0 || value > domain.MaxMessageBoxID {
		return 0
	}
	return int(value)
}

// parseReplyParameters reads reply_parameters, falling back to the legacy
// top-level reply_to_message_id and allow_sending_without_reply only when
// reply_parameters is absent (Client::get_reply_parameters). The second result
// is reply_parameters.ephemeral_message_id, which only ephemeral sends accept.
func parseReplyParameters(values map[string]string) (domain.BotAPIReplyParameters, int, error) {
	var out domain.BotAPIReplyParameters
	raw, present := values["reply_parameters"]
	if !present {
		out.MessageID = positiveMessageID(values["reply_to_message_id"])
		out.AllowSendingWithoutReply = apiBool(values["allow_sending_without_reply"])
		return out, 0, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out, 0, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
		return out, 0, errors.New("REPLY_PARAMETERS_INVALID")
	}
	invalid := errors.New("REPLY_PARAMETERS_INVALID")
	messageID, err := jsonOptionalInt64(fields["message_id"])
	if err != nil {
		return out, 0, invalid
	}
	ephemeralID, err := jsonOptionalInt64(fields["ephemeral_message_id"])
	if err != nil {
		return out, 0, invalid
	}
	if messageID > 0 && ephemeralID > 0 {
		return out, 0, invalid
	}
	if messageID > 0 && messageID <= domain.MaxMessageBoxID {
		out.MessageID = int(messageID)
	}
	ephemeralReplyID := 0
	if ephemeralID > 0 && ephemeralID <= domain.MaxMessageBoxID {
		ephemeralReplyID = int(ephemeralID)
	}
	if out.AllowSendingWithoutReply, err = jsonOptionalBool(fields["allow_sending_without_reply"]); err != nil {
		return out, 0, invalid
	}
	if chat, ok := fields["chat_id"]; ok && !jsonNull(chat) {
		if username, isUsername := botAPIReplyChatUsername(chat); isUsername {
			out.ChatUsername = username
		} else {
			chatID, err := jsonOptionalInt64(chat)
			if err != nil || chatID == 0 {
				return out, 0, errors.New("CHAT_ID_INVALID")
			}
			out.ChatID = chatID
		}
	}
	quote, err := jsonOptionalString(fields["quote"])
	if err != nil {
		return out, 0, invalid
	}
	if quote != "" {
		parseMode, err := jsonOptionalString(fields["quote_parse_mode"])
		if err != nil {
			return out, 0, invalid
		}
		rawEntities := ""
		if entities, ok := fields["quote_entities"]; ok && !jsonNull(entities) {
			rawEntities = string(entities)
		}
		out.Quote, out.QuoteEntities, err = botAPIFormattedTextRaw(quote, parseMode, rawEntities, domain.MaxMessageReplyQuoteLength, false)
		if err != nil {
			return out, 0, err
		}
		position, err := jsonOptionalInt64(fields["quote_position"])
		if err != nil || position < 0 || position > domain.MaxMessageReplyQuoteOffset {
			return out, 0, invalid
		}
		out.QuotePosition = int(position)
	}
	return out, ephemeralReplyID, nil
}

// parseLinkPreviewOptions reads link_preview_options, falling back to the
// legacy disable_web_page_preview flag when it is absent
// (Client::get_link_preview_options).
func parseLinkPreviewOptions(values map[string]string) (domain.BotAPILinkPreviewOptions, error) {
	raw := strings.TrimSpace(values["link_preview_options"])
	if raw == "" {
		return domain.BotAPILinkPreviewOptions{Disabled: apiBool(values["disable_web_page_preview"])}, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
		return domain.BotAPILinkPreviewOptions{}, errors.New("LINK_PREVIEW_OPTIONS_INVALID")
	}
	var out domain.BotAPILinkPreviewOptions
	var err error
	for _, field := range []struct {
		name  string
		value *bool
	}{
		{"is_disabled", &out.Disabled},
		{"prefer_small_media", &out.PreferSmallMedia},
		{"prefer_large_media", &out.PreferLargeMedia},
		{"show_above_text", &out.ShowAboveText},
	} {
		if *field.value, err = jsonOptionalBool(fields[field.name]); err != nil {
			return domain.BotAPILinkPreviewOptions{}, errors.New("LINK_PREVIEW_OPTIONS_INVALID")
		}
	}
	if out.URL, err = jsonOptionalString(fields["url"]); err != nil {
		return domain.BotAPILinkPreviewOptions{}, errors.New("LINK_PREVIEW_OPTIONS_INVALID")
	}
	out.URL = strings.TrimSpace(out.URL)
	return out, nil
}

// ephemeralMessageParameters is the Bot API 10.5 EphemeralMessageParameters
// object, or its legacy top-level fields.
type ephemeralMessageParameters struct {
	receiverUserID  int64
	callbackQueryID int64
	// replaceCallbackQueryMessage is accepted for compatibility; this server
	// cannot swap the originating message, so the ephemeral reply is shown
	// next to it instead.
	replaceCallbackQueryMessage bool
}

// parseEphemeralMessageParameters reads ephemeral_message_parameters first and
// falls back to the top-level receiver_user_id / callback_query_id /
// replace_callback_query_message only when the object is absent
// (Client::get_ephemeral_message_parameters). An object without either id is
// an error, never a silent public send.
func parseEphemeralMessageParameters(values map[string]string) (ephemeralMessageParameters, error) {
	var out ephemeralMessageParameters
	raw, present := values["ephemeral_message_parameters"]
	if !present {
		if receiver := strings.TrimSpace(values["receiver_user_id"]); receiver != "" {
			id, err := strconv.ParseInt(receiver, 10, 64)
			if err != nil || id <= 0 {
				return out, errors.New("USER_ID_INVALID")
			}
			out.receiverUserID = id
		}
		if callback := strings.TrimSpace(values["callback_query_id"]); callback != "" {
			id, err := strconv.ParseInt(callback, 10, 64)
			if err != nil || id == 0 {
				return out, errors.New("QUERY_ID_INVALID")
			}
			out.callbackQueryID = id
		}
		out.replaceCallbackQueryMessage = apiBool(values["replace_callback_query_message"])
		return out, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || fields == nil {
		return out, errors.New("EPHEMERAL_MESSAGE_PARAMETERS_INVALID")
	}
	if len(fields) == 0 {
		return out, nil
	}
	receiver, err := jsonOptionalInt64(fields["receiver_user_id"])
	if err != nil || receiver < 0 {
		return out, errors.New("USER_ID_INVALID")
	}
	callback, err := jsonOptionalInt64(fields["callback_query_id"])
	if err != nil {
		return out, errors.New("QUERY_ID_INVALID")
	}
	if out.replaceCallbackQueryMessage, err = jsonOptionalBool(fields["replace_callback_query_message"]); err != nil {
		return out, errors.New("EPHEMERAL_MESSAGE_PARAMETERS_INVALID")
	}
	if receiver == 0 && callback == 0 {
		return out, errors.New("USER_ID_INVALID")
	}
	out.receiverUserID, out.callbackQueryID = receiver, callback
	return out, nil
}

func positiveMessageID(raw string) int {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value <= 0 || value > domain.MaxMessageBoxID {
		return 0
	}
	return int(value)
}

func jsonNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// jsonObjectEmpty reports whether a request value is absent, null or {}.
func jsonObjectEmpty(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return true
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal([]byte(raw), &fields) == nil && len(fields) == 0
}

// jsonOptionalInt64 accepts a JSON number or a numeric string, like TDLib's
// get_optional_long_field; null or a missing field is zero.
func jsonOptionalInt64(raw json.RawMessage) (int64, error) {
	if jsonNull(raw) {
		return 0, nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err == nil {
		return strconv.ParseInt(number.String(), 10, 64)
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	return strconv.ParseInt(text, 10, 64)
}

// jsonOptionalBool accepts a JSON boolean or the strings TDLib's to_bool
// treats as true; null or a missing field is false.
func jsonOptionalBool(raw json.RawMessage) (bool, error) {
	if jsonNull(raw) {
		return false, nil
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err == nil {
		return value, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "yes", "1":
		return true, nil
	default:
		return false, nil
	}
}

func jsonOptionalString(raw json.RawMessage) (string, error) {
	if jsonNull(raw) {
		return "", nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return "", err
	}
	return text, nil
}
