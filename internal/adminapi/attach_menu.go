package adminapi

import (
	"errors"
	"net/http"

	"telesrv/internal/admin"
)

// Attach menu bots: review queue for bots registered for the attachment and
// side menu (admin.Service.AttachMenuBots / SetAttachMenuBotReview).

func (s *Server) handleAttachMenuBots(w http.ResponseWriter, r *http.Request) {
	view, err := s.svc.AttachMenuBots(r.Context())
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, admin.ErrAttachMenuUnavailable) {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, err.Error())
		return
	}
	if view.Bots == nil {
		view.Bots = []admin.AttachMenuBotView{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSetAttachMenuBotReview(w http.ResponseWriter, r *http.Request) {
	var req admin.SetAttachMenuBotReviewRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.svc.SetAttachMenuBotReview(r.Context(), req)
	writeCommandResult(w, result, err)
}
