package botapi

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

func inlineResultFromAPI(raw string) (domain.BotInlineResult, error) {
	if strings.TrimSpace(raw) == "" {
		return domain.BotInlineResult{}, errors.New("RESULT_ID_INVALID")
	}
	var payload apiInlineResult
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return domain.BotInlineResult{}, errors.New("RESULT_TYPE_INVALID")
	}
	if payload.ID == "" {
		return domain.BotInlineResult{}, errors.New("RESULT_ID_EMPTY")
	}
	if len(payload.ID) > domain.MaxBotInlineResultIDLen {
		return domain.BotInlineResult{}, errors.New("RESULT_ID_INVALID")
	}
	if payload.Type != "article" {
		return domain.BotInlineResult{}, errors.New("RESULT_TYPE_INVALID")
	}
	if payload.URL != "" && !validBotAPIHTTPSURL(payload.URL) {
		return domain.BotInlineResult{}, errors.New("BUTTON_URL_INVALID")
	}
	message, entities, noWebpage, err := inputTextMessageContentFromAPI(payload)
	if err != nil {
		return domain.BotInlineResult{}, err
	}
	markup, err := inlineReplyMarkupFromAPI(payload.ReplyMarkup)
	if err != nil {
		return domain.BotInlineResult{}, err
	}
	return domain.BotInlineResult{
		ID:          payload.ID,
		Type:        payload.Type,
		Title:       payload.Title,
		Description: payload.Description,
		URL:         payload.URL,
		Message:     message,
		Entities:    entities,
		ReplyMarkup: markup,
		NoWebpage:   noWebpage,
	}, nil
}

func inputTextMessageContentFromAPI(payload apiInlineResult) (string, []domain.MessageEntity, bool, error) {
	var content apiInputTextMessageContent
	if len(payload.InputMessageContent) > 0 && string(payload.InputMessageContent) != "null" {
		if err := json.Unmarshal(payload.InputMessageContent, &content); err != nil {
			return "", nil, false, errors.New("MESSAGE_EMPTY")
		}
	} else if payload.MessageText != "" {
		content.MessageText = payload.MessageText
	}
	message, entities, err := botAPIFormattedText(content.MessageText, content.ParseMode, content.Entities, domain.MaxMessageTextLength, true)
	if err != nil {
		return "", nil, false, err
	}
	noWebpage := content.DisableWebPagePreview || content.LinkPreviewOptions.IsDisabled
	return message, entities, noWebpage, nil
}

func messageEntitiesFromAPI(in []apiMessageEntity) ([]domain.MessageEntity, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > domain.MaxMessageEntityCount {
		return nil, errors.New("ENTITIES_TOO_LONG")
	}
	out := make([]domain.MessageEntity, 0, len(in))
	for _, entity := range in {
		if entity.Offset < 0 || entity.Length <= 0 {
			return nil, errors.New("ENTITY_BOUNDS_INVALID")
		}
		mapped, ok := apiEntityType(entity.Type)
		if !ok {
			return nil, errors.New("ENTITY_TYPE_UNSUPPORTED")
		}
		item := domain.MessageEntity{
			Type:   mapped,
			Offset: entity.Offset,
			Length: entity.Length,
		}
		switch mapped {
		case domain.MessageEntityTextURL:
			resolved, ok := botAPITextLinkEntity(entity.URL, entity.Offset, entity.Length)
			if !ok {
				return nil, errors.New("ENTITY_TYPE_UNSUPPORTED")
			}
			item = resolved
		case domain.MessageEntityMentionName:
			if entity.User != nil {
				item.UserID = entity.User.ID
			}
			if item.UserID <= 0 {
				return nil, errors.New("ENTITY_TYPE_UNSUPPORTED")
			}
		case domain.MessageEntityPre:
			item.Language = entity.Language
		case domain.MessageEntityBlockquote:
			item.Collapsed = entity.Type == "expandable_blockquote"
		case domain.MessageEntityCustomEmoji:
			id, err := strconv.ParseInt(entity.CustomEmojiID, 10, 64)
			if err != nil || id <= 0 {
				return nil, errors.New("ENTITY_TYPE_UNSUPPORTED")
			}
			item.DocumentID = id
		case domain.MessageEntityFormattedDate:
			formatted, err := botAPIFormattedDate(entity.UnixTime, entity.DateTimeFormat)
			if err != nil {
				return nil, errors.New("ENTITY_TYPE_UNSUPPORTED")
			}
			formatted.Offset, formatted.Length = entity.Offset, entity.Length
			item = formatted
		}
		out = append(out, item)
	}
	return out, nil
}

func apiEntityType(in string) (domain.MessageEntityType, bool) {
	switch in {
	case "bold":
		return domain.MessageEntityBold, true
	case "italic":
		return domain.MessageEntityItalic, true
	case "underline":
		return domain.MessageEntityUnderline, true
	case "strikethrough":
		return domain.MessageEntityStrike, true
	case "code":
		return domain.MessageEntityCode, true
	case "pre":
		return domain.MessageEntityPre, true
	case "text_link":
		return domain.MessageEntityTextURL, true
	case "text_mention":
		return domain.MessageEntityMentionName, true
	case "spoiler":
		return domain.MessageEntitySpoiler, true
	case "blockquote":
		return domain.MessageEntityBlockquote, true
	case "expandable_blockquote":
		return domain.MessageEntityBlockquote, true
	case "custom_emoji":
		return domain.MessageEntityCustomEmoji, true
	case "mention":
		return domain.MessageEntityMention, true
	case "hashtag":
		return domain.MessageEntityHashtag, true
	case "cashtag":
		return domain.MessageEntityCashtag, true
	case "bot_command":
		return domain.MessageEntityBotCommand, true
	case "url":
		return domain.MessageEntityURL, true
	case "email":
		return domain.MessageEntityEmail, true
	case "phone_number":
		return domain.MessageEntityPhone, true
	case "bank_card_number":
		return domain.MessageEntityBankCard, true
	case "date_time":
		return domain.MessageEntityFormattedDate, true
	default:
		return "", false
	}
}

func replyMarkupErrFromDomain(err error) error {
	switch {
	case errors.Is(err, domain.ErrButtonURLInvalid):
		return errors.New("BUTTON_URL_INVALID")
	case errors.Is(err, domain.ErrButtonDataInvalid):
		return errors.New("BUTTON_DATA_INVALID")
	default:
		return errors.New("BUTTON_INVALID")
	}
}

func preparedPeerTypesFromAPI(values map[string]string) []string {
	out := make([]string, 0, 5)
	if apiBool(values["allow_user_chats"]) {
		out = append(out, store.InlineQueryPeerTypePM)
	}
	if apiBool(values["allow_bot_chats"]) {
		out = append(out, store.InlineQueryPeerTypeBotPM)
	}
	if apiBool(values["allow_group_chats"]) {
		out = append(out, store.InlineQueryPeerTypeChat, store.InlineQueryPeerTypeMegagroup)
	}
	if apiBool(values["allow_channel_chats"]) {
		out = append(out, store.InlineQueryPeerTypeBroadcast)
	}
	return out
}

// apiBool is telegram-bot-api's to_bool: "true", "yes" and "1" in any case
// are true, everything else (including "t" and "on") is false.
func apiBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "yes", "1":
		return true
	default:
		return false
	}
}

func validBotAPIHTTPSURL(raw string) bool {
	if raw == "" || len(raw) > domain.MaxBotInlineWebURLLen || strings.TrimSpace(raw) != raw {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Host == "" || strings.ToLower(parsed.Scheme) != "https" {
		return false
	}
	return !strings.ContainsAny(parsed.Host, " \t\r\n")
}

type apiInlineResult struct {
	Type                string          `json:"type"`
	ID                  string          `json:"id"`
	Title               string          `json:"title"`
	Description         string          `json:"description"`
	URL                 string          `json:"url"`
	MessageText         string          `json:"message_text"`
	InputMessageContent json.RawMessage `json:"input_message_content"`
	ReplyMarkup         json.RawMessage `json:"reply_markup"`
}

type apiInputTextMessageContent struct {
	MessageText           string             `json:"message_text"`
	ParseMode             string             `json:"parse_mode"`
	Entities              []apiMessageEntity `json:"entities"`
	DisableWebPagePreview bool               `json:"disable_web_page_preview"`
	LinkPreviewOptions    struct {
		IsDisabled bool `json:"is_disabled"`
	} `json:"link_preview_options"`
}

type apiMessageEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url"`
	User   *struct {
		ID int64 `json:"id"`
	} `json:"user"`
	Language       string `json:"language"`
	CustomEmojiID  string `json:"custom_emoji_id"`
	UnixTime       int    `json:"unix_time"`
	DateTimeFormat string `json:"date_time_format"`
}

type apiChatAdministratorRights struct {
	IsAnonymous             bool `json:"is_anonymous"`
	CanManageChat           bool `json:"can_manage_chat"`
	CanDeleteMessages       bool `json:"can_delete_messages"`
	CanManageVideoChats     bool `json:"can_manage_video_chats"`
	CanRestrictMembers      bool `json:"can_restrict_members"`
	CanPromoteMembers       bool `json:"can_promote_members"`
	CanChangeInfo           bool `json:"can_change_info"`
	CanInviteUsers          bool `json:"can_invite_users"`
	CanPostStories          bool `json:"can_post_stories"`
	CanEditStories          bool `json:"can_edit_stories"`
	CanDeleteStories        bool `json:"can_delete_stories"`
	CanPostMessages         bool `json:"can_post_messages"`
	CanEditMessages         bool `json:"can_edit_messages"`
	CanPinMessages          bool `json:"can_pin_messages"`
	CanManageTopics         bool `json:"can_manage_topics"`
	CanManageDirectMessages bool `json:"can_manage_direct_messages"`
}

func domainRequestAdminRights(in *apiChatAdministratorRights) *domain.BotRequestAdminRights {
	if in == nil {
		return nil
	}
	return &domain.BotRequestAdminRights{
		Anonymous: in.IsAnonymous, ManageChat: in.CanManageChat, DeleteMessages: in.CanDeleteMessages,
		ManageVideoChats: in.CanManageVideoChats, RestrictMembers: in.CanRestrictMembers,
		PromoteMembers: in.CanPromoteMembers, ChangeInfo: in.CanChangeInfo, InviteUsers: in.CanInviteUsers,
		PostStories: in.CanPostStories, EditStories: in.CanEditStories, DeleteStories: in.CanDeleteStories,
		PostMessages: in.CanPostMessages, EditMessages: in.CanEditMessages, PinMessages: in.CanPinMessages,
		ManageTopics: in.CanManageTopics, ManageDirectMessages: in.CanManageDirectMessages,
	}
}
