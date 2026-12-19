package botapi

import (
	"context"
	"net/http"

	"telesrv/internal/domain"
)

// wave3-small: editGeneralForumTopic, closeGeneralForumTopic,
// reopenGeneralForumTopic, hideGeneralForumTopic and unhideGeneralForumTopic.
// The General topic keeps a title and closed/hidden state; hiding also
// closes it and reopening also unhides it, as in Telegram.

// GeneralForumTopicGatewayService edits the General forum topic. Optional.
type GeneralForumTopicGatewayService interface {
	BotAPIEditGeneralForumTopic(ctx context.Context, botID, chatID int64, edit domain.EditChannelForumTopicRequest) (bool, error)
}

func (h *handler) generalForumTopic(w http.ResponseWriter, r *http.Request, botID int64, method string) {
	gateway, ok := h.gateway.(GeneralForumTopicGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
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
	yes, no := true, false
	var edit domain.EditChannelForumTopicRequest
	switch method {
	case "editgeneralforumtopic":
		name := values["name"]
		edit.Title = &name
	case "closegeneralforumtopic":
		edit.Closed = &yes
	case "reopengeneralforumtopic":
		edit.Closed = &no
	case "hidegeneralforumtopic":
		edit.Hidden = &yes
	case "unhidegeneralforumtopic":
		edit.Hidden = &no
	}
	result, err := gateway.BotAPIEditGeneralForumTopic(r.Context(), botID, chatID, edit)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, result)
}
