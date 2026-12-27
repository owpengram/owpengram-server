package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// auditPageFilter is what the global Audit log page asks for: the text
// filters it always had, a date range, and keyset paging by row id (newest
// first) so an operator can walk the whole trail instead of the newest 200.
type auditPageFilter struct {
	Actor    string
	Action   string
	Status   string
	From     time.Time // inclusive; zero = no lower bound
	To       time.Time // exclusive; zero = no upper bound
	BeforeID int64     // 0 = from the newest row
	Limit    int
}

// AuditPageRow is one row of the paged listing. On top of AuditLogRow it
// carries the target's name so the table can read "Anna K." instead of
// "user:1234". The request JSON is deliberately not returned: a settings
// command's request can hold the values typed into the form.
type AuditPageRow struct {
	AuditLogRow
	TargetName string
}

// parseAuditPageFilter reads the query of GET /api/audit-logs. from and to are
// calendar days (YYYY-MM-DD) in UTC or RFC 3339 times; "to" as a day covers the
// whole day.
func parseAuditPageFilter(get func(string) string, maxLimit int) (auditPageFilter, error) {
	f := auditPageFilter{
		Actor:  strings.TrimSpace(get("actor")),
		Action: strings.TrimSpace(get("action")),
		Status: strings.TrimSpace(get("status")),
	}
	limit, err := parseAuditLogLimit(get("limit"), maxLimit)
	if err != nil {
		return f, err
	}
	f.Limit = limit
	if raw := strings.TrimSpace(get("before_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 0 {
			return f, fmt.Errorf("before_id must be a non-negative integer")
		}
		f.BeforeID = id
	}
	parse := func(name string, endOfDay bool) (time.Time, error) {
		raw := strings.TrimSpace(get(name))
		if raw == "" {
			return time.Time{}, nil
		}
		if day, err := time.Parse("2006-01-02", raw); err == nil {
			if endOfDay {
				return day.Add(24 * time.Hour), nil
			}
			return day, nil
		}
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			return at, nil
		}
		return time.Time{}, fmt.Errorf("%s must be a date (YYYY-MM-DD)", name)
	}
	if f.From, err = parse("from", false); err != nil {
		return f, err
	}
	if f.To, err = parse("to", true); err != nil {
		return f, err
	}
	if !f.From.IsZero() && !f.To.IsZero() && !f.To.After(f.From) {
		return f, fmt.Errorf("the end of the date range must be after its start")
	}
	return f, nil
}

// auditLogsPage is auditLogsGlobal with paging, a date range and the
// target's display name. It fetches one row more than asked to
// tell whether there is a next page.
func (s *readStore) auditLogsPage(ctx context.Context, f auditPageFilter) ([]AuditPageRow, bool, error) {
	var from, to *time.Time
	if !f.From.IsZero() {
		from = &f.From
	}
	if !f.To.IsZero() {
		to = &f.To
	}
	rows, err := s.pool.Query(ctx, `
SELECT a.id, a.command_id, a.actor, a.action, a.dry_run, a.reason, a.status, a.error, a.result, a.created_at,
	CASE WHEN a.target_user_id <> 0 THEN 'user' ELSE NULLIF(a.target_peer_type, '') END,
	CASE WHEN a.target_user_id <> 0 THEN a.target_user_id ELSE a.target_peer_id END,
	COALESCE(
		CASE WHEN a.target_user_id <> 0 THEN
			(SELECT NULLIF(TRIM(BOTH FROM (u.first_name::text || ' ' || u.last_name::text)), '') FROM users u WHERE u.id = a.target_user_id)
		WHEN a.target_peer_type = 'user' THEN
			(SELECT NULLIF(TRIM(BOTH FROM (u.first_name::text || ' ' || u.last_name::text)), '') FROM users u WHERE u.id = a.target_peer_id)
		WHEN a.target_peer_type = 'channel' THEN
			(SELECT NULLIF(c.title, '') FROM channels c WHERE c.id = a.target_peer_id)
		END, ''),
	COALESCE(a.request->'silent' = 'true'::jsonb, false)
FROM admin_audit_logs a
WHERE ($1 = '' OR strpos(lower(a.actor), lower($1)) > 0)
  AND ($2 = '' OR strpos(lower(a.action), lower($2)) > 0)
  AND ($3 = '' OR a.status = $3)
  AND ($4::timestamptz IS NULL OR a.created_at >= $4)
  AND ($5::timestamptz IS NULL OR a.created_at < $5)
  AND ($6 = 0 OR a.id < $6)
ORDER BY a.id DESC
LIMIT $7`, f.Actor, f.Action, f.Status, from, to, f.BeforeID, f.Limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("list audit log page: %w", err)
	}
	defer rows.Close()
	out := make([]AuditPageRow, 0, f.Limit)
	for rows.Next() {
		var a AuditPageRow
		var result []byte
		var targetType *string
		if err := rows.Scan(&a.ID, &a.CommandID, &a.Actor, &a.Action, &a.DryRun, &a.Reason,
			&a.Status, &a.Error, &result, &a.CreatedAt, &targetType, &a.TargetID, &a.TargetName, &a.Silent); err != nil {
			return nil, false, err
		}
		if targetType != nil {
			a.TargetType = *targetType
		}
		a.Result = prettyJSON(result)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > f.Limit
	if hasMore {
		out = out[:f.Limit]
	}
	return out, hasMore, nil
}
