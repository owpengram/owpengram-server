package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// handleAuditLogsAPI lists the global action trail for whoever holds
// audit.read. Filters are optional and combined: actor, action, a status of
// completed or failed and a date range (from/to); the list is paged newest
// first with before_id, and limit is capped so a spent month of commands
// cannot be dumped into the browser in one request.
func (s *server) handleAuditLogsAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	filter, err := parseAuditPageFilter(r.URL.Query().Get, 200)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	rows, hasMore, err := s.read.auditLogsPage(r.Context(), filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var nextBefore int64
	if hasMore && len(rows) > 0 {
		nextBefore = rows[len(rows)-1].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": rows, "has_more": hasMore, "next_before_id": nextBefore})
}

// parseAuditLogLimit parses an optional "limit" query value within 1..max,
// defaulting to max when absent.
func parseAuditLogLimit(raw string, max int) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return max, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("limit must be a positive integer")
	}
	if n > max {
		n = max
	}
	return n, nil
}
