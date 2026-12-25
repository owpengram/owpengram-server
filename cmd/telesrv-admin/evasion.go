package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/admin"
)

// Ban evasion (docs/ban-evasion.md): login and name history, linked accounts,
// restricted mode, IP bans and "Freeze network". Reads are proxied to the
// server's /v1/evasion/* admin API; writes go through the usual
// reason + dry-run + confirm command flow.
//
// Rights:
//   - the account trace (login history, IPs, devices, links) is account data:
//     accounts.read, like the rest of the account page;
//   - a channel's name history: channels.read;
//   - the review queues (flags, restricted, IP bans, case groups, settings) and
//     their actions: moderation.review;
//   - "Freeze network" freezes accounts, so it needs accounts.manage, the same
//     right as the single-account freeze.
func (s *server) registerEvasionRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/evasion/settings", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleEvasionSettingsAPI)))
	mux.Handle("GET /api/evasion/accounts/{id}", s.scopedRoute(permissionAccountsRead, http.HandlerFunc(s.handleAccountEvasionAPI)))
	mux.Handle("GET /api/evasion/channels/{id}/name-history", s.scopedRoute(permissionChannelsRead, http.HandlerFunc(s.handleChannelNameHistoryAPI)))
	mux.Handle("GET /api/evasion/links", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleEvasionLinksAPI)))
	mux.Handle("GET /api/evasion/restrictions", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleEvasionRestrictionsAPI)))
	mux.Handle("GET /api/evasion/ip-bans", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleEvasionIPBansAPI)))
	mux.Handle("GET /api/evasion/case-groups", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleEvasionCaseGroupsAPI)))
	mux.Handle("POST /api/actions/evasion-review-link", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleReviewEvasionLinkAPI)))
	mux.Handle("POST /api/actions/evasion-clear-restriction", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleClearEvasionRestrictionAPI)))
	mux.Handle("POST /api/actions/evasion-ip-ban", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleAddIPBanAPI)))
	mux.Handle("POST /api/actions/evasion-ip-ban-lift", s.scopedRoute(permissionModerationReview, http.HandlerFunc(s.handleLiftIPBanAPI)))
	mux.Handle("POST /api/actions/evasion-freeze-network", s.scopedRoute(permissionAccountsManage, http.HandlerFunc(s.handleFreezeNetworkAPI)))
}

// evasionQuery keeps only the query parameters the admin API understands, so
// the panel never forwards arbitrary input upstream.
func evasionQuery(r *http.Request, keys ...string) string {
	in := r.URL.Query()
	out := url.Values{}
	for _, key := range keys {
		if v := strings.TrimSpace(in.Get(key)); v != "" {
			out.Set(key, v)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "?" + out.Encode()
}

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

func (s *server) handleEvasionSettingsAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/evasion/settings", 1<<20)
}

func (s *server) handleAccountEvasionAPI(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid account id")
		return
	}
	s.proxyAdminJSONNoStore(w, r, fmt.Sprintf("/v1/evasion/accounts/%d", id)+evasionQuery(r, "live"), 8<<20)
}

func (s *server) handleChannelNameHistoryAPI(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid channel id")
		return
	}
	s.proxyAdminJSONNoStore(w, r, fmt.Sprintf("/v1/evasion/channels/%d/name-history", id), 4<<20)
}

func (s *server) handleEvasionLinksAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/evasion/links"+evasionQuery(r, "status", "min_score", "limit"), 8<<20)
}

func (s *server) handleEvasionRestrictionsAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/evasion/restrictions"+evasionQuery(r, "all"), 4<<20)
}

func (s *server) handleEvasionIPBansAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/evasion/ip-bans"+evasionQuery(r, "all"), 4<<20)
}

func (s *server) handleEvasionCaseGroupsAPI(w http.ResponseWriter, r *http.Request) {
	s.proxyAdminJSONNoStore(w, r, "/v1/evasion/case-groups", 4<<20)
}

type reviewEvasionLinkAPIRequest struct {
	CommandID    string `json:"command_id"`
	Reason       string `json:"reason"`
	Confirm      bool   `json:"confirm"`
	UserID       int64  `json:"user_id,string"`
	LinkedUserID int64  `json:"linked_user_id,string"`
	Review       string `json:"review"`
}

func (s *server) handleReviewEvasionLinkAPI(w http.ResponseWriter, r *http.Request) {
	var body reviewEvasionLinkAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.ReviewEvasionLinkRequest{
		CommandMeta:  s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "evasion-review-link"),
		UserID:       body.UserID,
		LinkedUserID: body.LinkedUserID,
		Review:       body.Review,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/evasion/links/review", req)
	writeCommandResultAPI(w, result, err)
}

type clearEvasionRestrictionAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	UserID    int64  `json:"user_id,string"`
}

func (s *server) handleClearEvasionRestrictionAPI(w http.ResponseWriter, r *http.Request) {
	var body clearEvasionRestrictionAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.ClearEvasionRestrictionRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "evasion-clear-restriction"),
		UserID:      body.UserID,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/evasion/restrictions/clear", req)
	writeCommandResultAPI(w, result, err)
}

type addIPBanAPIRequest struct {
	CommandID string    `json:"command_id"`
	Reason    string    `json:"reason"`
	Confirm   bool      `json:"confirm"`
	Network   string    `json:"network"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *server) handleAddIPBanAPI(w http.ResponseWriter, r *http.Request) {
	var body addIPBanAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.AddIPBanRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "evasion-ip-ban"),
		Network:     strings.TrimSpace(body.Network),
		ExpiresAt:   body.ExpiresAt,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/evasion/ip-bans", req)
	writeCommandResultAPI(w, result, err)
}

type liftIPBanAPIRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	ID        int64  `json:"id,string"`
}

func (s *server) handleLiftIPBanAPI(w http.ResponseWriter, r *http.Request) {
	var body liftIPBanAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	req := admin.LiftIPBanRequest{
		CommandMeta: s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "evasion-ip-ban-lift"),
		ID:          body.ID,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/evasion/ip-bans/lift", req)
	writeCommandResultAPI(w, result, err)
}

type freezeNetworkAPIRequest struct {
	CommandID      string    `json:"command_id"`
	Reason         string    `json:"reason"`
	Confirm        bool      `json:"confirm"`
	UserIDs        []string  `json:"user_ids"`
	Until          time.Time `json:"freeze_until"`
	AppealURL      string    `json:"freeze_appeal_url"`
	RevokeSessions bool      `json:"revoke_sessions"`
	DeleteChannels bool      `json:"delete_channels"`
	DeleteBots     bool      `json:"delete_bots"`
}

func (s *server) handleFreezeNetworkAPI(w http.ResponseWriter, r *http.Request) {
	var body freezeNetworkAPIRequest
	if !decodeAction(w, r, &body) {
		return
	}
	ids := make([]int64, 0, len(body.UserIDs))
	for _, raw := range body.UserIDs {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid account id in user_ids")
			return
		}
		ids = append(ids, id)
	}
	req := admin.FreezeNetworkRequest{
		CommandMeta:    s.commandMetaFromAPI(r, body.CommandID, body.Reason, body.Confirm, "evasion-freeze-network"),
		UserIDs:        ids,
		Until:          body.Until,
		AppealURL:      strings.TrimSpace(body.AppealURL),
		RevokeSessions: body.RevokeSessions,
		DeleteChannels: body.DeleteChannels,
		DeleteBots:     body.DeleteBots,
	}
	result, err := s.callAdminAPI(r.Context(), "/v1/evasion/freeze-network", req)
	writeCommandResultAPI(w, result, err)
}
