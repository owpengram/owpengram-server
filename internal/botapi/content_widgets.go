package botapi

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// wave4-content: widgets (Bot API 10.4).

func (h *handler) widgetGateway(w http.ResponseWriter) (WidgetGatewayService, bool) {
	gateway, ok := h.gateway.(WidgetGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
	return gateway, ok
}

// optionalWidgetData reads public_data / chat_data: absent is nil, any
// present value (an empty string included) is set.
func optionalWidgetData(values map[string]string, name string) (*string, string) {
	value, present := values[name]
	if !present {
		return nil, ""
	}
	if len(value) > domain.WidgetMaxDataBytes {
		return nil, strings.ToUpper(strings.TrimSuffix(name, "_data")) + "_DATA_TOO_LARGE"
	}
	if !domain.ValidWidgetData(value) {
		return nil, strings.ToUpper(strings.TrimSuffix(name, "_data")) + "_DATA_INVALID"
	}
	return &value, ""
}

// widgetCaption reads the caption fields shared by sendWidget and
// sendSharedWidget.
func widgetCaption(values map[string]string) (string, []domain.MessageEntity, error) {
	return botAPIFormattedTextRaw(values["caption"], values["parse_mode"], values["caption_entities"], domain.BotCaptionLengthLimit(), false)
}

func (h *handler) sendWidget(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.widgetGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	html := values["html"]
	if html == "" {
		writeAPIError(w, http.StatusBadRequest, "INPUT_MEDIA_WIDGET_HTML_INVALID")
		return
	}
	if len(html) > domain.WidgetMaxHTMLBytes {
		writeAPIError(w, http.StatusBadRequest, "INPUT_MEDIA_WIDGET_TOO_LARGE")
		return
	}
	input := domain.BotAPIWidgetInput{
		HTML: html, Width: apiInt(values["width"], 0), Height: apiInt(values["height"], 0),
		AllowQueries: apiBool(values["allow_queries"]), Shared: apiBool(values["is_shared"]),
		InvertMedia: apiBool(values["show_caption_above_media"]),
	}
	var errText string
	if input.PublicData, errText = optionalWidgetData(values, "public_data"); errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	if input.ChatData, errText = optionalWidgetData(values, "chat_data"); errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	var err error
	if input.Caption, input.Entities, err = widgetCaption(values); err != nil {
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
	msg, err := gateway.BotAPISendWidget(r.Context(), botID, chatID, input, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

func (h *handler) sendSharedWidget(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.widgetGateway(w)
	if !ok {
		return
	}
	values, _, chatID, ok := h.msgsSendPrelude(w, r, botID, false)
	if !ok {
		return
	}
	widgetID, ok := domain.ParseWidgetIDString(strings.TrimSpace(values["widget_id"]))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "WIDGET_ID_INVALID")
		return
	}
	input := domain.BotAPISharedWidgetInput{WidgetID: widgetID, InvertMedia: apiBool(values["show_caption_above_media"])}
	var errText string
	if input.ChatData, errText = optionalWidgetData(values, "chat_data"); errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	var err error
	if input.Caption, input.Entities, err = widgetCaption(values); err != nil {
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
	msg, err := gateway.BotAPISendSharedWidget(r.Context(), botID, chatID, input, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

func (h *handler) answerWidgetQuery(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.widgetGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	queryID, err := strconv.ParseInt(strings.TrimSpace(values["widget_query_id"]), 10, 64)
	if err != nil || queryID == 0 {
		writeAPIError(w, http.StatusBadRequest, "QUERY_ID_INVALID")
		return
	}
	data := values["data"]
	if len(data) > domain.WidgetMaxAnswerBytes {
		writeAPIError(w, http.StatusBadRequest, "WIDGET_RESULT_TOO_LARGE")
		return
	}
	if !domain.ValidWidgetData(data) {
		writeAPIError(w, http.StatusBadRequest, "WIDGET_DATA_INVALID")
		return
	}
	if err := gateway.BotAPIAnswerWidgetQuery(r.Context(), botID, queryID, data); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) editMessageWidgetData(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.widgetGateway(w)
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
	edit := domain.BotAPIWidgetDataEdit{ChatID: target.chatID, MessageID: target.messageID, Inline: target.inline}
	var errText string
	if edit.PublicData, errText = optionalWidgetData(values, "public_data"); errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	if edit.ChatData, errText = optionalWidgetData(values, "chat_data"); errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	if edit.PublicData == nil && edit.ChatData == nil {
		writeAPIError(w, http.StatusBadRequest, "WIDGET_DATA_NOT_MODIFIED")
		return
	}
	if err := gateway.BotAPIEditMessageWidgetData(r.Context(), botID, edit); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

func (h *handler) editSharedWidgetData(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.widgetGateway(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	widgetID, ok := domain.ParseWidgetIDString(strings.TrimSpace(values["widget_id"]))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "WIDGET_ID_INVALID")
		return
	}
	publicData, errText := optionalWidgetData(values, "public_data")
	if errText != "" {
		writeAPIError(w, http.StatusBadRequest, errText)
		return
	}
	if publicData == nil {
		writeAPIError(w, http.StatusBadRequest, "Parameter \"public_data\" is required")
		return
	}
	cacheTime := 0
	if raw := strings.TrimSpace(values["cache_time"]); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "CACHE_TIME_INVALID")
			return
		}
		cacheTime = domain.ClampWidgetCacheTime(value)
	}
	if err := gateway.BotAPIEditSharedWidgetData(r.Context(), botID, widgetID, *publicData, cacheTime); err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, true)
}

// apiWidgetMedia is Message.widget (the Widget object).
func apiWidgetMedia(media *domain.MessageMedia) map[string]any {
	if media == nil || media.Widget == nil {
		return nil
	}
	widget := media.Widget
	out := map[string]any{"html": domain.WidgetHTML(widget.Payload)}
	if widget.WidgetID != 0 {
		out["id"] = domain.WidgetIDString(widget.WidgetID)
	}
	if widget.Width > 0 {
		out["width"] = widget.Width
	}
	if widget.Height > 0 {
		out["height"] = widget.Height
	}
	if widget.PublicData != "" {
		out["public_data"] = widget.PublicData
	}
	if widget.ChatData != "" {
		out["chat_data"] = widget.ChatData
	}
	return map[string]any{"widget": out}
}

// apiMediaIsWidget reports whether the projected media is a widget, which
// takes a caption and show_caption_above_media.
func apiMediaIsWidget(media map[string]any) bool {
	_, ok := media["widget"]
	return ok
}

// apiWidgetQuery is Update.widget_query (WidgetQuery) or
// Update.shared_widget_query (SharedWidgetQuery).
func apiWidgetQuery(event domain.BotAPIEvent, shared bool, users map[int64]domain.User, channels map[int64]domain.Channel) map[string]any {
	query := event.WidgetQuery
	out := map[string]any{
		"id":   strconv.FormatInt(query.QueryID, 10),
		"from": apiUser(apiKnownUser(users, event.ActorUserID)),
		"type": apiWidgetQueryType(*query),
		"data": string(query.Data),
	}
	if shared {
		out["widget_id"] = domain.WidgetIDString(query.WidgetID)
		return out
	}
	if event.Chat.ID != 0 && query.MessageID > 0 {
		out["chat"] = apiChat(event.Chat, users, channels)
		out["message_id"] = query.MessageID
	}
	if query.InlineMessageID != nil {
		if id, ok := encodeBotAPIInlineMessageID(*query.InlineMessageID); ok {
			out["inline_message_id"] = id
		}
	}
	out["chat_instance"] = strconv.FormatInt(query.ChatInstance, 10)
	if query.ChatType != "" {
		out["chat_type"] = query.ChatType
	}
	if query.WidgetID != 0 {
		out["widget_id"] = domain.WidgetIDString(query.WidgetID)
	}
	return out
}

// apiWidgetQueryType is the WidgetQueryType object.
func apiWidgetQueryType(query domain.BotAPIWidgetQuery) map[string]any {
	out := map[string]any{"type": query.Type}
	if wallet := query.Wallet; wallet != nil && query.Type != "data" {
		item := map[string]any{"address": wallet.Address, "amount": strconv.FormatInt(wallet.Amount, 10)}
		if len(wallet.PublicKey) > 0 {
			item["public_key"] = hex.EncodeToString(wallet.PublicKey)
			item["state_init"] = base64.StdEncoding.EncodeToString(wallet.StateInit)
		}
		out["wallet"] = item
	}
	switch query.Type {
	case "sign_data":
		out["sign_data"] = query.SignData
	case "sent_transaction":
		out["msg_hash"] = query.MsgHash
	}
	return out
}
