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

// Bot API wave 2, "msgs" area: forwardMessage(s), copyMessage(s),
// sendMediaGroup, sendPoll, stopPoll, sendDice, editMessageMedia,
// editMessageLiveLocation, stopMessageLiveLocation and setMessageReaction.
// Request parsing follows telegram-bot-api's Client.cpp; the gateway does the
// chat access checks and delivery.

// MessagesWave2GatewayService is the gateway surface of these methods.
// Optional like the other surfaces; gateway_contract_test pins the production
// Router to it.
type MessagesWave2GatewayService interface {
	BotAPIForwardMessages(ctx context.Context, botID, chatID, fromChatID int64, messageIDs []int, skipFailures bool, videoStartTimestamp int, opts domain.BotAPISendOptions) ([]domain.Message, error)
	BotAPICopyMessages(ctx context.Context, botID, chatID, fromChatID int64, messageIDs []int, skipFailures bool, copyOpts domain.BotAPICopyOptions, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) ([]domain.Message, error)
	BotAPISendMediaGroup(ctx context.Context, botID, chatID int64, items []domain.BotAPIMediaGroupItem, opts domain.BotAPISendOptions) ([]domain.Message, error)
	BotAPISendPoll(ctx context.Context, botID, chatID int64, input domain.BotAPIPollInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPIStopPoll(ctx context.Context, botID, chatID int64, messageID int, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
	BotAPISendDice(ctx context.Context, botID, chatID int64, emoji string, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPIEditMessageMedia(ctx context.Context, botID, chatID int64, messageID int, input domain.BotAPIEditMediaInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
	BotAPIEditInlineMessageMedia(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, input domain.BotAPIEditMediaInput, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error)
	BotAPIEditMessageLiveLocation(ctx context.Context, botID, chatID int64, messageID int, input domain.BotAPILiveLocationEdit, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
	BotAPIEditInlineMessageLiveLocation(ctx context.Context, botID int64, inlineMessageID domain.BotInlineMessageID, input domain.BotAPILiveLocationEdit, setReplyMarkup bool, replyMarkup *domain.MessageReplyMarkup) (bool, error)
	BotAPISetMessageReaction(ctx context.Context, botID, chatID int64, messageID int, reactions []domain.MessageReaction, big bool) (bool, error)
}

const (
	botAPIMaxPollOptions        = 12
	botAPIMaxPollQuestionLength = 300
	botAPIMaxPollOptionLength   = 100
	botAPIMaxPollExplanation    = 200
	botAPIMaxPollDescription    = 1024
	botAPIMinPollOpenPeriod     = 5
	botAPIMaxPollOpenPeriod     = 2628000
)

func (h *handler) msgsGateway(w http.ResponseWriter) (MessagesWave2GatewayService, bool) {
	gateway, ok := h.gateway.(MessagesWave2GatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotImplemented, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

// msgsSendPrelude reads a send-style request: business connections and
// ephemeral targets are refused (these methods only post ordinary messages),
// and chat_id is resolved.
func (h *handler) msgsSendPrelude(w http.ResponseWriter, r *http.Request, botID int64, withFiles bool) (map[string]string, map[string]uploadedFile, int64, bool) {
	var (
		values map[string]string
		files  map[string]uploadedFile
		err    error
	)
	if withFiles {
		values, files, err = requestValuesWithFiles(r)
	} else {
		values, err = requestValues(r)
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return nil, nil, 0, false
	}
	if strings.TrimSpace(values["business_connection_id"]) != "" {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return nil, nil, 0, false
	}
	if _, isEphemeral, err := parseEphemeralSendTarget(values); err != nil || isEphemeral {
		// An ephemeral target would otherwise be dropped and the message
		// posted for the whole chat.
		writeAPIError(w, http.StatusBadRequest, "EPHEMERAL_MESSAGE_ID_INVALID")
		return nil, nil, 0, false
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return nil, nil, 0, false
	}
	return values, files, chatID, true
}

func optionalReplyMarkup(values map[string]string) (*domain.MessageReplyMarkup, error) {
	raw := strings.TrimSpace(values["reply_markup"])
	if raw == "" {
		return nil, nil
	}
	return replyMarkupFromAPI(json.RawMessage(raw))
}

func apiMessageIDResult(msg domain.Message) map[string]any {
	return map[string]any{"message_id": msg.ID}
}

// forwardMessage / forwardMessages.
func (h *handler) forwardMessages(w http.ResponseWriter, r *http.Request, botID int64, many bool) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	fromChatID, ok := h.resolveChatID(r.Context(), botID, values["from_chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	ids, ok := msgsMessageIDs(w, values, many)
	if !ok {
		return
	}
	opts, err := msgsResendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	start := 0
	if !many {
		start = apiInt(values["video_start_timestamp"], 0)
	}
	sent, err := gateway.BotAPIForwardMessages(r.Context(), botID, chatID, fromChatID, ids, many, start, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	if many {
		writeAPIOK(w, apiMessageIDResults(sent))
		return
	}
	h.writeSentMessage(w, r, botID, sent[0])
}

// copyMessage / copyMessages.
func (h *handler) copyMessages(w http.ResponseWriter, r *http.Request, botID int64, many bool) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	fromChatID, ok := h.resolveChatID(r.Context(), botID, values["from_chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	ids, ok := msgsMessageIDs(w, values, many)
	if !ok {
		return
	}
	var copyOpts domain.BotAPICopyOptions
	var markup *domain.MessageReplyMarkup
	var opts domain.BotAPISendOptions
	var err error
	if many {
		copyOpts.RemoveCaption = apiBool(values["remove_caption"])
		opts, err = msgsResendOptions(values)
	} else {
		if _, present := values["caption"]; present {
			copyOpts.SetCaption = true
			copyOpts.Caption, copyOpts.Entities, err = botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], domain.BotCaptionLengthLimit(), false)
			if err != nil {
				writeAPIError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if raw, present := values["show_caption_above_media"]; present {
			copyOpts.SetInvertMedia, copyOpts.InvertMedia = true, apiBool(raw)
		}
		copyOpts.VideoStartTimestamp = apiInt(values["video_start_timestamp"], 0)
		if markup, err = optionalReplyMarkup(values); err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		opts, err = parseSendOptions(values)
		opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	sent, err := gateway.BotAPICopyMessages(r.Context(), botID, chatID, fromChatID, ids, many, copyOpts, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	if many {
		writeAPIOK(w, apiMessageIDResults(sent))
		return
	}
	writeAPIOK(w, apiMessageIDResult(sent[0]))
}

func apiMessageIDResults(sent []domain.Message) []map[string]any {
	out := make([]map[string]any, 0, len(sent))
	for _, msg := range sent {
		out = append(out, apiMessageIDResult(msg))
	}
	return out
}

// msgsMessageIDs reads message_id (one) or message_ids (1-100).
func msgsMessageIDs(w http.ResponseWriter, values map[string]string, many bool) ([]int, bool) {
	if !many {
		id := apiInt(values["message_id"], 0)
		if id <= 0 || id > domain.MaxMessageBoxID {
			writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
			return nil, false
		}
		return []int{id}, true
	}
	ids, err := botAPIMessageIDs(values["message_ids"], 100)
	if err == nil && len(ids) == 0 {
		err = errors.New("MESSAGE_IDS_INVALID")
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return ids, true
}

// msgsResendOptions are the options forwardMessage(s) and copyMessages take:
// disable_notification, protect_content and message_thread_id (no reply,
// link preview or effect).
func msgsResendOptions(values map[string]string) (domain.BotAPISendOptions, error) {
	opts, err := parseSendOptions(values)
	if err != nil {
		return domain.BotAPISendOptions{}, err
	}
	return domain.BotAPISendOptions{Silent: opts.Silent, NoForwards: opts.NoForwards, TopMessageID: opts.TopMessageID}, nil
}

// sendMediaGroup sends 2-10 InputMedia as one album.
func (h *handler) sendMediaGroup(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, files, chatID, ok := h.msgsSendPrelude(w, r, botID, true)
	if !ok {
		return
	}
	// wave3-small: Client.cpp's texts; one item is a valid album.
	var rawItems []json.RawMessage
	rawMedia := []byte(strings.TrimSpace(values["media"]))
	if err := json.Unmarshal(rawMedia, &rawItems); err != nil {
		if json.Valid(rawMedia) {
			writeAPIError(w, http.StatusBadRequest, "BOTAPI_MEDIA_NOT_ARRAY")
		} else {
			writeAPIError(w, http.StatusBadRequest, "MEDIA_GROUP_INVALID")
		}
		return
	}
	if len(rawItems) == 0 {
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_MEDIA_GROUP_EMPTY")
		return
	}
	if len(rawItems) > 10 {
		writeAPIError(w, http.StatusBadRequest, "BOTAPI_MEDIA_GROUP_TOO_MANY")
		return
	}
	items := make([]domain.BotAPIMediaGroupItem, 0, len(rawItems))
	for _, raw := range rawItems {
		item, err := parseInputMedia(raw, files)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, err.Error())
			return
		}
		switch item.Kind {
		case "photo", "video", "document", "audio":
		default:
			writeAPIError(w, http.StatusBadRequest, "MEDIA_GROUPED_INVALID")
			return
		}
		items = append(items, domain.BotAPIMediaGroupItem{
			Kind: item.Kind, File: item.File, Caption: item.Caption, Entities: item.Entities,
			Spoiler: item.Spoiler, InvertMedia: item.InvertMedia,
		})
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	sent, err := gateway.BotAPISendMediaGroup(r.Context(), botID, chatID, items, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	users := []domain.User(nil)
	if self, err := h.gateway.BotAPISelf(r.Context(), botID); err == nil && self.ID != 0 {
		users = append(users, self)
	}
	out := make([]map[string]any, 0, len(sent))
	for _, msg := range sent {
		out = append(out, h.apiResultMessage(r.Context(), botID, msg, users))
	}
	writeAPIOK(w, out)
}

// parseInputMedia reads one InputMedia object (sendMediaGroup,
// editMessageMedia). Files come as attach://<name>, file_id or HTTP URL.
func parseInputMedia(raw json.RawMessage, files map[string]uploadedFile) (domain.BotAPIEditMediaInput, error) {
	values, ok := jsonObjectValues(raw)
	if !ok {
		return domain.BotAPIEditMediaInput{}, errors.New("MEDIA_INVALID")
	}
	kind := strings.TrimSpace(values["type"])
	switch kind {
	case "photo", "video", "animation", "audio", "document":
	default:
		return domain.BotAPIEditMediaInput{}, errors.New("MEDIA_INVALID")
	}
	file, ok := botAPIInputMediaFile(values, files)
	if !ok {
		return domain.BotAPIEditMediaInput{}, errors.New("FILE_ID_INVALID")
	}
	caption, entities, err := botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], domain.BotCaptionLengthLimit(), false)
	if err != nil {
		return domain.BotAPIEditMediaInput{}, err
	}
	return domain.BotAPIEditMediaInput{
		Kind: kind, File: file, Caption: caption, Entities: entities,
		Spoiler: apiBool(values["has_spoiler"]), InvertMedia: apiBool(values["show_caption_above_media"]),
	}, nil
}

// botAPIInputMediaFile is the file of an InputMedia: media plus the
// thumbnail, cover, start_timestamp and supports_streaming fields, which in an
// InputMedia can only name attach:// uploads (no default multipart field).
func botAPIInputMediaFile(values map[string]string, files map[string]uploadedFile) (domain.BotAPIFileInput, bool) {
	locationKey, remoteURL, fileName, mimeType, fileBytes, ok := mediaInput(values["media"], files, "")
	if !ok {
		return domain.BotAPIFileInput{}, false
	}
	input := domain.BotAPIFileInput{
		LocationKey: locationKey, RemoteURL: remoteURL, FileName: fileName, MimeType: mimeType, Bytes: fileBytes,
		Width: apiInt(values["width"], 0), Height: apiInt(values["height"], 0), Duration: apiInt(values["duration"], 0),
		Title: values["title"], Performer: values["performer"],
	}
	botAPIFileInputExtrasFrom(&input, values, files, "", "")
	return input, true
}

// botAPIFileInputExtras adds thumbnail, cover, start_timestamp and
// supports_streaming of a send method to its file.
func botAPIFileInputExtras(input *domain.BotAPIFileInput, values map[string]string, files map[string]uploadedFile) {
	botAPIFileInputExtrasFrom(input, values, files, "thumbnail", "cover")
}

func botAPIFileInputExtrasFrom(input *domain.BotAPIFileInput, values map[string]string, files map[string]uploadedFile, thumbField, coverField string) {
	if input == nil {
		return
	}
	// Telegram takes a thumbnail only as a new upload.
	if _, _, _, _, thumb, ok := mediaInput(values["thumbnail"], files, thumbField); ok && len(thumb) > 0 {
		input.Thumbnail = thumb
	}
	if raw := strings.TrimSpace(values["cover"]); raw != "" || (coverField != "" && len(files[coverField].Bytes) > 0) {
		if key, remoteURL, name, mime, data, ok := mediaInput(raw, files, coverField); ok {
			input.Cover = &domain.BotAPIFileInput{LocationKey: key, RemoteURL: remoteURL, FileName: name, MimeType: mime, Bytes: data}
		}
	}
	if start := apiInt(values["start_timestamp"], 0); start > 0 {
		input.StartTimestamp = start
	}
	if raw, present := values["supports_streaming"]; present && strings.TrimSpace(raw) != "" {
		input.SupportsStreamingSet, input.SupportsStreaming = true, apiBool(raw)
	}
}

// jsonObjectValues flattens a JSON object into the string form request values
// have: strings unquoted, other values as their JSON text, null dropped.
func jsonObjectValues(raw json.RawMessage) (map[string]string, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, false
	}
	out := make(map[string]string, len(fields))
	for key, value := range fields {
		if jsonNull(value) {
			continue
		}
		var text string
		if json.Unmarshal(value, &text) == nil {
			out[key] = text
			continue
		}
		out[key] = strings.TrimSpace(string(value))
	}
	return out, true
}

// botAPIReplyChatUsername reports reply_parameters.chat_id given as
// "@username".
func botAPIReplyChatUsername(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", false
	}
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "@") || len(text) < 2 {
		return "", false
	}
	return strings.TrimPrefix(text, "@"), true
}

// sendPoll.
func (h *handler) sendPoll(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	input, err := parsePollInput(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	markup, err := optionalReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	msg, err := gateway.BotAPISendPoll(r.Context(), botID, chatID, input, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

// parsePollInput reads the sendPoll parameters (Client.cpp get_input_poll):
// options are InputPollOption objects or, as older bots send them, strings.
func parsePollInput(values map[string]string) (domain.BotAPIPollInput, error) {
	var input domain.BotAPIPollInput
	var err error
	input.Question, input.QuestionEntities, err = botAPIFormattedTextRaw(values["question"], values["question_parse_mode"], values["question_entities"], botAPIMaxPollQuestionLength, false)
	if err != nil {
		return input, err
	}
	if strings.TrimSpace(input.Question) == "" {
		return input, errors.New("POLL_QUESTION_INVALID")
	}
	var rawOptions []json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(values["options"])), &rawOptions); err != nil {
		return input, errors.New("POLL_OPTIONS_INVALID")
	}
	// wave3-small: TDLib's texts; a single option goes to the server, which
	// refuses it with the bare POLL_ANSWERS_INVALID.
	switch {
	case len(rawOptions) == 0:
		return input, errors.New("BOTAPI_POLL_NO_OPTIONS")
	case len(rawOptions) > botAPIMaxPollOptions:
		return input, errors.New("BOTAPI_POLL_TOO_MANY_OPTIONS")
	case len(rawOptions) < 2:
		return input, errors.New("POLL_ANSWERS_INVALID")
	}
	for _, raw := range rawOptions {
		var option domain.BotAPIPollOption
		var text string
		if json.Unmarshal(raw, &text) == nil {
			option.Text = text
		} else {
			fields, ok := jsonObjectValues(raw)
			if !ok {
				return input, errors.New("POLL_OPTIONS_INVALID")
			}
			option.Text, option.Entities, err = botAPIFormattedTextRaw(fields["text"], fields["text_parse_mode"], fields["text_entities"], botAPIMaxPollOptionLength, false)
			if err != nil {
				return input, err
			}
		}
		if strings.TrimSpace(option.Text) == "" {
			return input, errors.New("POLL_OPTION_INVALID")
		}
		input.Options = append(input.Options, option)
	}
	input.Anonymous = true
	if raw, present := values["is_anonymous"]; present && strings.TrimSpace(raw) != "" {
		input.Anonymous = apiBool(raw)
	}
	switch strings.TrimSpace(values["type"]) {
	case "", "regular":
	case "quiz":
		input.Quiz = true
	default:
		return input, errors.New("POLL_TYPE_INVALID")
	}
	input.MultipleAnswer = apiBool(values["allows_multiple_answers"])
	if input.Quiz {
		ids, err := pollCorrectOptionIDs(values, len(input.Options))
		if err != nil {
			return input, err
		}
		input.CorrectOptionIDs = ids
		input.Explanation, input.ExplanationEntities, err = botAPIFormattedTextRaw(values["explanation"], values["explanation_parse_mode"], values["explanation_entities"], botAPIMaxPollExplanation, false)
		if err != nil {
			return input, err
		}
	}
	// wave3-small: open_period is clamped to 0..2628000 like Client.cpp's
	// get_integer_arg; a period the server can't take is its bare code.
	input.OpenPeriod = min(max(apiInt(values["open_period"], 0), 0), botAPIMaxPollOpenPeriod)
	if input.OpenPeriod != 0 && input.OpenPeriod < botAPIMinPollOpenPeriod {
		return input, errors.New("POLL_OPEN_PERIOD_INVALID")
	}
	if input.OpenPeriod == 0 {
		input.CloseDate = apiInt(values["close_date"], 0)
	}
	input.Closed = apiBool(values["is_closed"])
	input.Description, input.DescriptionEntities, err = botAPIFormattedTextRaw(values["description"], values["description_parse_mode"], values["description_entities"], botAPIMaxPollDescription, false)
	if err != nil {
		return input, err
	}
	return input, nil
}

// pollCorrectOptionIDs reads correct_option_id, or correct_option_ids when the
// bot sends the list form.
func pollCorrectOptionIDs(values map[string]string, optionCount int) ([]int, error) {
	invalid := errors.New("POLL_CORRECT_OPTION_INVALID")
	var ids []int
	if raw := strings.TrimSpace(values["correct_option_ids"]); raw != "" {
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return nil, invalid
		}
	} else if raw := strings.TrimSpace(values["correct_option_id"]); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil {
			return nil, invalid
		}
		ids = []int{id}
	}
	if len(ids) == 0 {
		return nil, errors.New("BOTAPI_POLL_CORRECT_OPTIONS_EMPTY") // wave3-small
	}
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id < 0 || id >= optionCount {
			return nil, invalid
		}
		if _, dup := seen[id]; dup {
			return nil, invalid
		}
		seen[id] = struct{}{}
	}
	return ids, nil
}

// stopPoll.
func (h *handler) stopPoll(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	if target.inline != nil {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return
	}
	markup, setMarkup, err := optionalInlineReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	msg, err := gateway.BotAPIStopPoll(r.Context(), botID, target.chatID, target.messageID, setMarkup, markup)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	projected := apiMessageMedia(msg.Media, nil, nil)
	poll, ok := projected["poll"]
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return
	}
	writeAPIOK(w, poll)
}

// sendDice.
func (h *handler) sendDice(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	markup, err := optionalReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts, err := parseSendOptions(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	msg, err := gateway.BotAPISendDice(r.Context(), botID, chatID, strings.TrimSpace(values["emoji"]), markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

// editMessageMedia.
func (h *handler) editMessageMedia(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, files, err := requestValuesWithFiles(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	input, err := parseInputMedia(json.RawMessage(strings.TrimSpace(values["media"])), files)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	markup, setMarkup, err := optionalInlineReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if target.inline != nil {
		if len(input.File.Bytes) > 0 || len(input.File.Thumbnail) > 0 {
			// Telegram: an inline message's media can't be a new upload.
			writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
			return
		}
		edited, err := gateway.BotAPIEditInlineMessageMedia(r.Context(), botID, *target.inline, input, setMarkup, markup)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, edited)
		return
	}
	msg, err := gateway.BotAPIEditMessageMedia(r.Context(), botID, target.chatID, target.messageID, input, setMarkup, markup)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeEditedMessage(w, r, botID, msg)
}

// editMessageLiveLocation / stopMessageLiveLocation.
func (h *handler) editMessageLiveLocation(w http.ResponseWriter, r *http.Request, botID int64, stop bool) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	target, ok := h.messageActionTarget(w, r, botID, values)
	if !ok {
		return
	}
	input := domain.BotAPILiveLocationEdit{Stop: stop}
	if !stop {
		latitude, latErr := strconv.ParseFloat(strings.TrimSpace(values["latitude"]), 64)
		longitude, longErr := strconv.ParseFloat(strings.TrimSpace(values["longitude"]), 64)
		accuracy, accuracyErr := strconv.ParseFloat(defaultString(values["horizontal_accuracy"], "0"), 64)
		heading := apiInt(values["heading"], 0)
		radius := apiInt(values["proximity_alert_radius"], 0)
		period := apiInt(values["live_period"], 0)
		if latErr != nil || longErr != nil || accuracyErr != nil || latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 ||
			accuracy < 0 || accuracy > botAPIMaxHorizontalAccuracy || heading < 0 || heading > botAPIMaxHeading ||
			radius < 0 || radius > botAPIMaxProximityRadius || period < 0 {
			writeAPIError(w, http.StatusBadRequest, "MEDIA_INVALID")
			return
		}
		input.Latitude, input.Longitude, input.HorizontalAccuracy = latitude, longitude, int(accuracy)
		input.Heading, input.ProximityAlertRadius, input.LivePeriod = heading, radius, period
	}
	markup, setMarkup, err := optionalInlineReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if target.inline != nil {
		edited, err := gateway.BotAPIEditInlineMessageLiveLocation(r.Context(), botID, *target.inline, input, setMarkup, markup)
		if err != nil {
			writeGatewayError(w, err)
			return
		}
		writeAPIOK(w, edited)
		return
	}
	msg, err := gateway.BotAPIEditMessageLiveLocation(r.Context(), botID, target.chatID, target.messageID, input, setMarkup, markup)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeEditedMessage(w, r, botID, msg)
}

// setMessageReaction.
func (h *handler) setMessageReaction(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.msgsGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return
	}
	messageID := apiInt(values["message_id"], 0)
	if messageID <= 0 || messageID > domain.MaxMessageBoxID {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return
	}
	reactions, err := parseReactionTypes(values["reaction"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	done, err := gateway.BotAPISetMessageReaction(r.Context(), botID, chatID, messageID, reactions, apiBool(values["is_big"]))
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, done)
}

// parseReactionTypes reads a ReactionType array. A paid reaction can't be set
// by bots (Telegram: REACTION_INVALID).
func parseReactionTypes(raw string) ([]domain.MessageReaction, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, errors.New("REACTION_INVALID")
	}
	out := make([]domain.MessageReaction, 0, len(items))
	for _, item := range items {
		fields, ok := jsonObjectValues(item)
		if !ok {
			return nil, errors.New("REACTION_INVALID")
		}
		switch fields["type"] {
		case "emoji":
			emoji := strings.TrimSpace(fields["emoji"])
			if emoji == "" {
				return nil, errors.New("REACTION_INVALID")
			}
			out = append(out, domain.MessageReaction{Type: domain.MessageReactionEmoji, Emoticon: emoji})
		case "custom_emoji":
			id, err := strconv.ParseInt(strings.TrimSpace(fields["custom_emoji_id"]), 10, 64)
			if err != nil || id == 0 {
				return nil, errors.New("REACTION_INVALID")
			}
			out = append(out, domain.MessageReaction{Type: domain.MessageReactionCustomEmoji, DocumentID: id})
		default:
			return nil, errors.New("REACTION_INVALID")
		}
	}
	return out, nil
}
