package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"telesrv/internal/admin"
	"telesrv/internal/app/evasion"
)

// Login history, name history, IP bans, the linked-accounts hint and "Freeze
// network" (docs/login-history-and-ip-bans.md). The service methods live in
// internal/admin/evasion.go; an admin service without them answers 503.

type evasionAPI interface {
	EvasionSettings() (admin.EvasionSettingsView, error)
	AccountEvasion(ctx context.Context, userID int64, live bool) (admin.AccountEvasionView, error)
	ChannelNameHistory(ctx context.Context, channelID int64) ([]evasion.ProfileChange, error)
	IPBans(ctx context.Context, includeInactive bool) ([]evasion.IPBan, error)
	AddIPBan(ctx context.Context, req admin.AddIPBanRequest) (admin.CommandResult, error)
	LiftIPBan(ctx context.Context, req admin.LiftIPBanRequest) (admin.CommandResult, error)
	FreezeNetwork(ctx context.Context, req admin.FreezeNetworkRequest) (admin.CommandResult, error)
}

func (s *Server) registerEvasionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/evasion/settings", s.authenticated(s.handleEvasionSettings))
	mux.HandleFunc("GET /v1/evasion/accounts/{id}", s.authenticated(s.handleAccountEvasion))
	mux.HandleFunc("GET /v1/evasion/channels/{id}/name-history", s.authenticated(s.handleChannelNameHistory))
	mux.HandleFunc("GET /v1/evasion/ip-bans", s.authenticated(s.handleIPBans))
	mux.HandleFunc("POST /v1/evasion/ip-bans", s.authenticated(s.handleAddIPBan))
	mux.HandleFunc("POST /v1/evasion/ip-bans/lift", s.authenticated(s.handleLiftIPBan))
	mux.HandleFunc("POST /v1/evasion/freeze-network", s.authenticated(s.handleFreezeNetwork))
}

func (s *Server) evasion(w http.ResponseWriter) (evasionAPI, bool) {
	api, ok := s.svc.(evasionAPI)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, admin.ErrEvasionUnavailable.Error())
		return nil, false
	}
	return api, true
}

func writeEvasionReadError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, admin.ErrEvasionUnavailable) {
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, err.Error())
}

func (s *Server) handleEvasionSettings(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	view, err := api.EvasionSettings()
	if err != nil {
		writeEvasionReadError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleAccountEvasion(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	userID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	live := r.URL.Query().Get("live") != "0"
	view, err := api.AccountEvasion(r.Context(), userID, live)
	if err != nil {
		writeEvasionReadError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleChannelNameHistory(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	channelID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || channelID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid channel id")
		return
	}
	changes, err := api.ChannelNameHistory(r.Context(), channelID)
	if err != nil {
		writeEvasionReadError(w, err)
		return
	}
	if changes == nil {
		changes = []evasion.ProfileChange{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"changes": changes})
}

func (s *Server) handleIPBans(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	bans, err := api.IPBans(r.Context(), r.URL.Query().Get("all") == "1")
	if err != nil {
		writeEvasionReadError(w, err)
		return
	}
	if bans == nil {
		bans = []evasion.IPBan{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"bans": bans})
}

func (s *Server) handleAddIPBan(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	var req admin.AddIPBanRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := api.AddIPBan(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleLiftIPBan(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	var req admin.LiftIPBanRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := api.LiftIPBan(r.Context(), req)
	writeCommandResult(w, result, err)
}

func (s *Server) handleFreezeNetwork(w http.ResponseWriter, r *http.Request) {
	api, ok := s.evasion(w)
	if !ok {
		return
	}
	var req admin.FreezeNetworkRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := api.FreezeNetwork(r.Context(), req)
	writeCommandResult(w, result, err)
}
