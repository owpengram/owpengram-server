package main

import (
	"net/http"

	"telesrv/internal/admin"
)

// Attach menu page: bots registered for the attachment (paperclip) and side
// menu, with Approve / Promote / Disable. Proxied to the telesrv admin API,
// which owns the bots service.

func (s *server) handleAttachMenuBotsAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/attach-menu-bots", 2<<20)
}

type setAttachMenuBotReviewAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	BotUserID int64  `json:"bot_user_id,string"`
	Status    string `json:"status"`
	Promoted  bool   `json:"promoted"`
}

func (s *server) handleSetAttachMenuBotReviewAPI(w http.ResponseWriter, r *http.Request) {
	var body setAttachMenuBotReviewAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.SetAttachMenuBotReviewRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "set-attach-menu-bot-review"),
		BotUserID:   body.BotUserID,
		Status:      body.Status,
		Promoted:    body.Promoted,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/attach-menu-bots/review", req)
	writeCommandResultAPI(w, result, err)
}
