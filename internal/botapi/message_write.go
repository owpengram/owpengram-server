package botapi

import (
	"context"
	"net/http"

	"telesrv/internal/domain"
)

// MessageContextGatewayService loads what a sent or edited message refers
// to, so the method's result is the same Message the bot would get in an
// update: chat with title and type, sender_chat, forward origin users and
// chats, and the whole replied message. Optional: without it the result is
// projected from users alone.
type MessageContextGatewayService interface {
	BotAPIMessageContext(ctx context.Context, botID int64, msg domain.Message) (domain.UpdateEvent, error)
}

// writeAPIMessage writes msg as the result of a send or edit method.
func (h *handler) writeAPIMessage(w http.ResponseWriter, r *http.Request, botID int64, msg domain.Message, users []domain.User) {
	writeAPIOK(w, h.apiResultMessage(r.Context(), botID, msg, users))
}

func (h *handler) apiResultMessage(ctx context.Context, botID int64, msg domain.Message, users []domain.User) map[string]any {
	if _, ok := domain.BotAPIBusinessConnectionFrom(ctx); ok { // wave4-business
		return h.apiBusinessResultMessage(ctx, botID, msg, users)
	}
	loader, ok := h.gateway.(MessageContextGatewayService)
	if !ok {
		return apiMessage(msg, users)
	}
	event, err := loader.BotAPIMessageContext(ctx, botID, msg)
	if err != nil {
		return apiMessage(msg, users)
	}
	merged := append([]domain.User(nil), users...)
	for _, u := range event.Users {
		if !apiUsersContain(merged, u.ID) {
			merged = append(merged, u)
		}
	}
	return apiMessageWithReply(msg, event.BotAPIReplyTo, merged, event.Channels)
}

func apiUsersContain(users []domain.User, id int64) bool {
	for _, u := range users {
		if u.ID == id {
			return true
		}
	}
	return false
}
