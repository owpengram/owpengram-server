package botapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// wave4-content: checklists (Bot API 9.1). sendChecklist and
// editMessageChecklist act on behalf of a business account only, so they
// need business_connection_id.

// checklistEntityAllowed lists the entity types InputChecklist keeps: bold,
// italic, underline, strikethrough, spoiler, custom_emoji and date_time.
// TDLib drops the others instead of failing.
func checklistEntityAllowed(kind domain.MessageEntityType) bool {
	switch kind {
	case domain.MessageEntityBold, domain.MessageEntityItalic, domain.MessageEntityUnderline,
		domain.MessageEntityStrike, domain.MessageEntitySpoiler, domain.MessageEntityCustomEmoji,
		domain.MessageEntityFormattedDate:
		return true
	}
	return false
}

func checklistEntities(entities []domain.MessageEntity) []domain.MessageEntity {
	out := entities[:0:0]
	for _, entity := range entities {
		if checklistEntityAllowed(entity.Type) {
			out = append(out, entity)
		}
	}
	return out
}

// parseInputChecklist reads an InputChecklist: a title of 1-255 characters,
// 1-30 tasks with unique positive ids and 1-100 characters of text.
func parseInputChecklist(raw string) (domain.MessageTodo, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.MessageTodo{}, errors.New("Parameter \"checklist\" is required")
	}
	values, ok := jsonObjectValues(json.RawMessage(raw))
	if !ok {
		return domain.MessageTodo{}, errors.New("Can't parse checklist JSON object")
	}
	// The limits are checked after parsing, with the checklist's own errors.
	title, titleEntities, err := botAPIFormattedTextRaw(values["title"], values["parse_mode"], values["title_entities"], domain.MaxMessageTextLength, false)
	if err != nil {
		return domain.MessageTodo{}, err
	}
	if strings.TrimSpace(title) == "" {
		return domain.MessageTodo{}, errors.New("TODO_TITLE_EMPTY")
	}
	if utf8.RuneCountInString(title) > domain.MaxChecklistTitle {
		return domain.MessageTodo{}, errors.New("TODO_TITLE_TOO_LONG")
	}
	var rawTasks []json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(values["tasks"])), &rawTasks); err != nil {
		return domain.MessageTodo{}, errors.New("Can't parse checklist tasks")
	}
	if len(rawTasks) == 0 {
		return domain.MessageTodo{}, errors.New("TODO_ITEMS_EMPTY")
	}
	if len(rawTasks) > domain.MaxChecklistTasks {
		return domain.MessageTodo{}, errors.New("TODO_ITEMS_TOO_MANY")
	}
	out := domain.MessageTodo{
		Title: title, TitleEntities: checklistEntities(titleEntities),
		OthersCanAppend:   apiBool(values["others_can_add_tasks"]),
		OthersCanComplete: apiBool(values["others_can_mark_tasks_as_done"]),
	}
	seen := make(map[int]struct{}, len(rawTasks))
	for _, rawTask := range rawTasks {
		task, ok := jsonObjectValues(rawTask)
		if !ok {
			return domain.MessageTodo{}, errors.New("Can't parse InputChecklistTask: expected an Object")
		}
		id := apiInt(task["id"], 0)
		if id <= 0 {
			return domain.MessageTodo{}, errors.New("TODO_ITEM_ID_INVALID")
		}
		if _, dup := seen[id]; dup {
			return domain.MessageTodo{}, errors.New("TODO_ITEM_DUPLICATE")
		}
		seen[id] = struct{}{}
		text, entities, err := botAPIFormattedTextRaw(task["text"], task["parse_mode"], task["text_entities"], domain.MaxMessageTextLength, false)
		if err != nil {
			return domain.MessageTodo{}, err
		}
		if strings.TrimSpace(text) == "" {
			return domain.MessageTodo{}, errors.New("TODO_ITEM_EMPTY")
		}
		if utf8.RuneCountInString(text) > domain.MaxChecklistTaskText {
			return domain.MessageTodo{}, errors.New("TODO_ITEM_TOO_LONG")
		}
		out.Items = append(out.Items, domain.MessageTodoItem{ID: id, Title: text, Entities: checklistEntities(entities)})
	}
	return out, nil
}

// checklistPrelude reads what sendChecklist and editMessageChecklist share:
// the business connection, the chat, the checklist and an inline keyboard.
func (h *handler) checklistPrelude(w http.ResponseWriter, r *http.Request, botID int64) (map[string]string, domain.BotAPIChecklistTarget, domain.MessageTodo, *domain.MessageReplyMarkup, bool) {
	var target domain.BotAPIChecklistTarget
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return nil, target, domain.MessageTodo{}, nil, false
	}
	target.BusinessConnectionID = strings.TrimSpace(values["business_connection_id"])
	if target.BusinessConnectionID == "" {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return nil, target, domain.MessageTodo{}, nil, false
	}
	chatID, ok := h.resolveChatID(r.Context(), botID, values["chat_id"])
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "CHAT_ID_INVALID")
		return nil, target, domain.MessageTodo{}, nil, false
	}
	target.ChatID = chatID
	checklist, err := parseInputChecklist(values["checklist"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return nil, target, domain.MessageTodo{}, nil, false
	}
	markup, err := optionalReplyMarkup(values)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return nil, target, domain.MessageTodo{}, nil, false
	}
	if markup != nil && markup.Kind() != domain.MessageReplyMarkupInline {
		// Checklists take an inline keyboard only.
		writeAPIError(w, http.StatusBadRequest, "REPLY_MARKUP_INVALID")
		return nil, target, domain.MessageTodo{}, nil, false
	}
	return values, target, checklist, markup, true
}

func (h *handler) sendChecklist(w http.ResponseWriter, r *http.Request, botID int64) {
	values, target, checklist, markup, ok := h.checklistPrelude(w, r, botID)
	if !ok {
		return
	}
	// parseSendOptions refuses a business connection for ordinary sends;
	// here it is the point of the method.
	plain := make(map[string]string, len(values))
	for key, value := range values {
		if key != "business_connection_id" && key != "message_thread_id" && key != "direct_messages_topic_id" {
			plain[key] = value
		}
	}
	opts, err := parseSendOptions(plain)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	opts.InvertMedia, opts.Spoiler, opts.LinkPreview = false, false, domain.BotAPILinkPreviewOptions{}
	gateway, ok := h.gateway.(BusinessChecklistGatewayService)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return
	}
	msg, err := gateway.BotAPISendBusinessChecklist(r.Context(), botID, target, checklist, markup, opts)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeSentMessage(w, r, botID, msg)
}

func (h *handler) editMessageChecklist(w http.ResponseWriter, r *http.Request, botID int64) {
	values, target, checklist, markup, ok := h.checklistPrelude(w, r, botID)
	if !ok {
		return
	}
	target.MessageID = apiInt(values["message_id"], 0)
	if target.MessageID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "MESSAGE_ID_INVALID")
		return
	}
	gateway, ok := h.gateway.(BusinessChecklistGatewayService)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return
	}
	msg, err := gateway.BotAPIEditBusinessChecklist(r.Context(), botID, target, checklist, markup)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	h.writeEditedMessage(w, r, botID, msg)
}
