package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// BotAPIRequestStatRow is one aggregated Bot API gateway counter over the
// selected window: a bot, a method, the HTTP status it got and the error
// marker (empty on success).
type BotAPIRequestStatRow struct {
	BotUserID   int64     `json:"bot_user_id"`
	BotUsername string    `json:"bot_username"`
	Method      string    `json:"method"`
	Status      int       `json:"status"`
	Error       string    `json:"error"`
	Count       int64     `json:"count"`
	LastAt      time.Time `json:"last_at"`
}

const (
	botAPIStatsDefaultDays = 7
	botAPIStatsMaxDays     = 90
	botAPIStatsMaxRows     = 500
)

// BotAPIRequestStats sums the per-day counters of the last days days, for one
// bot (botUserID > 0) or all bots, largest first.
func (s *readStore) BotAPIRequestStats(ctx context.Context, botUserID int64, days int) ([]BotAPIRequestStatRow, error) {
	if days <= 0 {
		days = botAPIStatsDefaultDays
	}
	if days > botAPIStatsMaxDays {
		days = botAPIStatsMaxDays
	}
	rows, err := s.pool.Query(ctx, `
SELECT st.bot_user_id, COALESCE(NULLIF(u.username, ''), p.username_lower, ''),
       st.method, st.status, st.error, SUM(st.count)::bigint, MAX(st.last_at)
FROM bot_api_request_stats st
LEFT JOIN users u ON u.id = st.bot_user_id
LEFT JOIN peer_usernames p ON p.peer_type = 'user' AND p.peer_id = st.bot_user_id AND p.editable
WHERE st.day > (now() AT TIME ZONE 'UTC')::date - $2::int
  AND ($1::bigint = 0 OR st.bot_user_id = $1)
GROUP BY st.bot_user_id, u.username, p.username_lower, st.method, st.status, st.error
ORDER BY SUM(st.count) DESC, st.bot_user_id, st.method
LIMIT $3`, botUserID, days, botAPIStatsMaxRows)
	if err != nil {
		return nil, fmt.Errorf("bot api request stats: %w", err)
	}
	defer rows.Close()
	out := make([]BotAPIRequestStatRow, 0, 64)
	for rows.Next() {
		var row BotAPIRequestStatRow
		if err := rows.Scan(&row.BotUserID, &row.BotUsername, &row.Method, &row.Status, &row.Error, &row.Count, &row.LastAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// handleBotAPIStatsAPI serves GET /api/bot-api-stats?days=N[&bot_id=ID].
func (s *server) handleBotAPIStatsAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	days := botAPIStatsDefaultDays
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > botAPIStatsMaxDays {
			writeAPIError(w, http.StatusBadRequest, "invalid days")
			return
		}
		days = n
	}
	var botID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("bot_id")); raw != "" {
		id, err := parseInt64(raw)
		if err != nil || id < 0 {
			writeAPIError(w, http.StatusBadRequest, "invalid bot_id")
			return
		}
		botID = id
	}
	rows, err := s.read.BotAPIRequestStats(r.Context(), botID, days)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "bot_id": botID, "rows": rows})
}
