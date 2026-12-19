package botapi

import (
	"context"
	"net/http"

	"telesrv/internal/domain"
)

// wave4-content: checklists, suggested posts, widgets and prepared keyboard
// buttons (Bot API 9.1-10.5).

// WidgetGatewayService carries the widget methods. Optional surface.
type WidgetGatewayService interface {
	BotAPISendWidget(ctx context.Context, botID, chatID int64, input domain.BotAPIWidgetInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPISendSharedWidget(ctx context.Context, botID, chatID int64, input domain.BotAPISharedWidgetInput, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPIAnswerWidgetQuery(ctx context.Context, botID, queryID int64, data string) error
	BotAPIEditMessageWidgetData(ctx context.Context, botID int64, edit domain.BotAPIWidgetDataEdit) error
	BotAPIEditSharedWidgetData(ctx context.Context, botID, widgetID int64, publicData string, cacheTime int) error
}

// SuggestedPostGatewayService carries approveSuggestedPost and
// declineSuggestedPost. Optional surface.
type SuggestedPostGatewayService interface {
	BotAPIApproveSuggestedPost(ctx context.Context, botID, chatID int64, messageID, sendDate int) error
	BotAPIDeclineSuggestedPost(ctx context.Context, botID, chatID int64, messageID int, comment string) error
}

// PreparedKeyboardButtonGatewayService carries savePreparedKeyboardButton.
// Optional surface.
type PreparedKeyboardButtonGatewayService interface {
	BotAPISavePreparedKeyboardButton(ctx context.Context, botID, userID int64, button domain.MarkupButton) (string, error)
}

// BusinessChecklistGatewayService sends and edits a checklist on behalf of a
// business account (sendChecklist, editMessageChecklist). Business
// connections belong to the business area; until a gateway implements this
// surface both methods answer "business connection not found".
type BusinessChecklistGatewayService interface {
	BotAPISendBusinessChecklist(ctx context.Context, botID int64, target domain.BotAPIChecklistTarget, checklist domain.MessageTodo, replyMarkup *domain.MessageReplyMarkup, opts domain.BotAPISendOptions) (domain.Message, error)
	BotAPIEditBusinessChecklist(ctx context.Context, botID int64, target domain.BotAPIChecklistTarget, checklist domain.MessageTodo, replyMarkup *domain.MessageReplyMarkup) (domain.Message, error)
}

// dispatchContent routes this area's methods; false when method is not one
// of them.
func (h *handler) dispatchContent(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "sendwidget":
		h.sendWidget(w, r, botID)
	case "sendsharedwidget":
		h.sendSharedWidget(w, r, botID)
	case "answerwidgetquery":
		h.answerWidgetQuery(w, r, botID)
	case "editmessagewidgetdata":
		h.editMessageWidgetData(w, r, botID)
	case "editsharedwidgetdata":
		h.editSharedWidgetData(w, r, botID)
	case "sendchecklist":
		h.sendChecklist(w, r, botID)
	case "editmessagechecklist":
		h.editMessageChecklist(w, r, botID)
	case "approvesuggestedpost":
		h.approveSuggestedPost(w, r, botID)
	case "declinesuggestedpost":
		h.declineSuggestedPost(w, r, botID)
	case "savepreparedkeyboardbutton":
		h.savePreparedKeyboardButton(w, r, botID)
	default:
		return false
	}
	return true
}

// apiContentErrorTexts are TDLib's texts for this area's errors. A marker
// left out reaches the bot as is ("Bad Request: WIDGET_ID_INVALID"), as
// Telegram passes MTProto errors it has no text for.
var apiContentErrorTexts = map[string]apiErrorText{
	"BUSINESS_CONNECTION_INVALID":     {0, "business connection not found"},
	"REPLY_MARKUP_INVALID":            {0, "inline keyboard expected"},
	"TODO_TITLE_EMPTY":                {0, "checklist title must be non-empty"},
	"TODO_TITLE_TOO_LONG":             {0, "checklist title is too long"},
	"TODO_ITEMS_EMPTY":                {0, "checklist must have 1-30 tasks"},
	"TODO_ITEMS_TOO_MANY":             {0, "checklist must have 1-30 tasks"},
	"TODO_ITEM_ID_INVALID":            {0, "checklist task identifier must be positive"},
	"TODO_ITEM_DUPLICATE":             {0, "duplicate checklist task identifier"},
	"TODO_ITEM_EMPTY":                 {0, "checklist task text must be non-empty"},
	"TODO_ITEM_TOO_LONG":              {0, "checklist task text is too long"},
	"SUGGESTED_POST_COMMENT_TOO_LONG": {0, "comment is too long"},
	"BUTTON_TYPE_INVALID":             {0, "unsupported button type specified"},
	"WIDGET_DATA_NOT_MODIFIED":        {0, "widget data is not modified"},
}

func init() {
	for marker, entry := range apiContentErrorTexts {
		if _, exists := apiErrorTexts[marker]; !exists {
			apiErrorTexts[marker] = entry
		}
	}
}
