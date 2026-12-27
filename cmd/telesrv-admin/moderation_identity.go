package main

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The moderation queue and case page are read from the main server's admin API,
// which speaks in peer ids. An operator has to see people: a name, an
// @username and whether the account is already frozen or marked scam, for the
// reported target and for the reporter alike. GET /api/moderation/people fills
// that in from the panel's own read store, plus a category per case (the most
// frequent report reason) and who sent each report.

// maxModerationPeopleIDs caps every id list of one request: the queue asks for
// at most one page (100 cases) and a case page for at most 100 reports.
const maxModerationPeopleIDs = 200

// ModerationPerson is one account as the moderation pages show it.
type ModerationPerson struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	Frozen    bool   `json:"frozen"`
	Scam      bool   `json:"scam"`
	Fake      bool   `json:"fake"`
	Deleted   bool   `json:"deleted"`
	Bot       bool   `json:"bot"`
}

// ModerationChat is one channel or group as the moderation pages show it.
type ModerationChat struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Username  string `json:"username"`
	Broadcast bool   `json:"broadcast"`
	Megagroup bool   `json:"megagroup"`
	Scam      bool   `json:"scam"`
	Fake      bool   `json:"fake"`
	Deleted   bool   `json:"deleted"`
}

// ModerationReportInfo is who sent a report, why and when.
type ModerationReportInfo struct {
	ReporterUserID int64     `json:"reporter_user_id"`
	Reason         string    `json:"reason"`
	CreatedAt      time.Time `json:"created_at"`
}

// ModerationPeople is the answer of GET /api/moderation/people. Map keys are
// decimal ids (JSON object keys are strings anyway).
type ModerationPeople struct {
	Users      map[string]ModerationPerson     `json:"users"`
	Channels   map[string]ModerationChat       `json:"channels"`
	Categories map[string]string               `json:"categories"`
	Reports    map[string]ModerationReportInfo `json:"reports"`
}

// parseModerationIDs reads a comma-separated list of positive ids, dropping
// duplicates. It refuses junk and lists longer than the cap instead of
// silently truncating them.
func parseModerationIDs(raw string) ([]int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	seen := map[int64]bool{}
	var out []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid id %q", part)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) > maxModerationPeopleIDs {
		return nil, fmt.Errorf("at most %d ids per list", maxModerationPeopleIDs)
	}
	return out, nil
}

// mergeIDs returns the union of a and b in ascending order.
func mergeIDs(a, b []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, list := range [][]int64{a, b} {
		for _, id := range list {
			if id > 0 && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (s *server) handleModerationPeopleAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	q := r.URL.Query()
	users, err := parseModerationIDs(q.Get("users"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "users: "+err.Error())
		return
	}
	channels, err := parseModerationIDs(q.Get("channels"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "channels: "+err.Error())
		return
	}
	cases, err := parseModerationIDs(q.Get("cases"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "cases: "+err.Error())
		return
	}
	reports, err := parseModerationIDs(q.Get("reports"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "reports: "+err.Error())
		return
	}
	out, err := s.read.ModerationPeople(r.Context(), users, channels, cases, reports)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ModerationPeople resolves users, channels, case categories and report
// senders in one go. Reporters of the listed reports are added to Users.
func (s *readStore) ModerationPeople(ctx context.Context, userIDs, channelIDs, caseIDs, reportIDs []int64) (ModerationPeople, error) {
	out := ModerationPeople{
		Users:      map[string]ModerationPerson{},
		Channels:   map[string]ModerationChat{},
		Categories: map[string]string{},
		Reports:    map[string]ModerationReportInfo{},
	}
	if len(reportIDs) > 0 {
		rows, err := s.pool.Query(ctx, `
SELECT id, reporter_user_id, reason, created_at
FROM moderation_reports
WHERE id = ANY($1::bigint[])`, reportIDs)
		if err != nil {
			return out, fmt.Errorf("moderation reports: %w", err)
		}
		var reporters []int64
		for rows.Next() {
			var id int64
			var info ModerationReportInfo
			if err := rows.Scan(&id, &info.ReporterUserID, &info.Reason, &info.CreatedAt); err != nil {
				rows.Close()
				return out, fmt.Errorf("scan moderation report: %w", err)
			}
			out.Reports[strconv.FormatInt(id, 10)] = info
			reporters = append(reporters, info.ReporterUserID)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
		userIDs = mergeIDs(userIDs, reporters)
	}
	if len(userIDs) > 0 {
		rows, err := s.pool.Query(ctx, `
SELECT u.id, u.first_name, u.last_name,
	COALESCE(NULLIF(u.username, ''), p.username_lower, ''),
	COALESCE(r.frozen, false), u.scam, u.fake, u.deleted_at IS NOT NULL, u.is_bot
FROM users u
LEFT JOIN account_restrictions r ON r.user_id = u.id
LEFT JOIN peer_usernames p ON p.peer_type = 'user' AND p.peer_id = u.id AND p.editable
WHERE u.id = ANY($1::bigint[])`, userIDs)
		if err != nil {
			return out, fmt.Errorf("moderation users: %w", err)
		}
		for rows.Next() {
			var p ModerationPerson
			if err := rows.Scan(&p.ID, &p.FirstName, &p.LastName, &p.Username, &p.Frozen, &p.Scam, &p.Fake, &p.Deleted, &p.Bot); err != nil {
				rows.Close()
				return out, fmt.Errorf("scan moderation user: %w", err)
			}
			out.Users[strconv.FormatInt(p.ID, 10)] = p
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	if len(channelIDs) > 0 {
		rows, err := s.pool.Query(ctx, `
SELECT c.id, c.title, COALESCE(NULLIF(c.username, ''), p.username_lower, ''),
	c.broadcast, c.megagroup, c.scam, c.fake, c.deleted
FROM channels c
LEFT JOIN peer_usernames p ON p.peer_type = 'channel' AND p.peer_id = c.id AND p.editable
WHERE c.id = ANY($1::bigint[])`, channelIDs)
		if err != nil {
			return out, fmt.Errorf("moderation channels: %w", err)
		}
		for rows.Next() {
			var c ModerationChat
			if err := rows.Scan(&c.ID, &c.Title, &c.Username, &c.Broadcast, &c.Megagroup, &c.Scam, &c.Fake, &c.Deleted); err != nil {
				rows.Close()
				return out, fmt.Errorf("scan moderation channel: %w", err)
			}
			out.Channels[strconv.FormatInt(c.ID, 10)] = c
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	if len(caseIDs) > 0 {
		// The category of a case is the reason most of its reports give; a tie
		// goes to the reason reported most recently.
		rows, err := s.pool.Query(ctx, `
SELECT DISTINCT ON (cr.case_id) cr.case_id, r.reason
FROM moderation_case_reports cr
JOIN moderation_reports r ON r.id = cr.report_id
WHERE cr.case_id = ANY($1::bigint[])
GROUP BY cr.case_id, r.reason
ORDER BY cr.case_id, count(*) DESC, max(r.created_at) DESC, r.reason`, caseIDs)
		if err != nil {
			return out, fmt.Errorf("moderation categories: %w", err)
		}
		for rows.Next() {
			var caseID int64
			var reason string
			if err := rows.Scan(&caseID, &reason); err != nil {
				rows.Close()
				return out, fmt.Errorf("scan moderation category: %w", err)
			}
			out.Categories[strconv.FormatInt(caseID, 10)] = reason
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	return out, nil
}
