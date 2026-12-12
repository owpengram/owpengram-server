package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/admin"
)

// Day notes: short operator annotations on a UTC day of the Overview's
// statistics ("account count corrected after the abuse cleanup"), so a dip or
// a spike keeps its reason. They live in server_stats_notes, apart from the
// collector's server_stats_daily, and are read uncached -- a note just added
// must show on the next load, not after the activity cache's minute.
//
// Adding and deleting go through runOperatorCommand like the panel's other
// local writes, so each lands in admin_commands and the audit log with the
// operator who did it.

const (
	// maxStatsNoteRunes caps a note; the table's CHECK enforces the same.
	maxStatsNoteRunes  = 500
	statsNoteDayLayout = "2006-01-02"
)

var (
	errStatsNoteNotFound = errors.New("note not found")

	// The oldest day a note may be put on. Anything earlier is a typo: this
	// server has no statistics from before it.
	statsNoteEarliestDay = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
)

// StatsNote is one note on one UTC day.
type StatsNote struct {
	ID        int64  `json:"id"`
	Day       string `json:"day"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
	CreatedBy string `json:"created_by"`
}

// StatsNotes lists the notes on the last `days` UTC days (0 = all of them),
// oldest day first and, within a day, in the order they were added -- the same
// window DashboardActivityRange answers for the same range.
func (s *readStore) StatsNotes(ctx context.Context, days int) ([]StatsNote, error) {
	var from time.Time
	if days > 0 {
		now := time.Now().UTC()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		from = today.AddDate(0, 0, -(days - 1))
	}
	rows, err := s.pool.Query(ctx, `
SELECT id, to_char(day, 'YYYY-MM-DD'), text, created_at, created_by
FROM server_stats_notes
WHERE day >= $1
ORDER BY day, id`, from)
	if err != nil {
		return nil, fmt.Errorf("stats notes: %w", err)
	}
	defer rows.Close()
	out := []StatsNote{}
	for rows.Next() {
		n, err := scanStatsNote(rows)
		if err != nil {
			return nil, fmt.Errorf("stats notes: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func scanStatsNote(row pgx.Row) (StatsNote, error) {
	var n StatsNote
	var at time.Time
	if err := row.Scan(&n.ID, &n.Day, &n.Text, &at, &n.CreatedBy); err != nil {
		return StatsNote{}, err
	}
	n.CreatedAt = at.UTC().Format(time.RFC3339)
	return n, nil
}

// validateStatsNote parses the day (a UTC calendar day, not in the future) and
// tidies the text: trimmed, line breaks and tabs folded to spaces, other
// control characters refused, 1..maxStatsNoteRunes characters.
func validateStatsNote(day, text string, now time.Time) (time.Time, string, error) {
	d, err := time.Parse(statsNoteDayLayout, strings.TrimSpace(day))
	if err != nil {
		return time.Time{}, "", fmt.Errorf("day must be a date like 2026-12-12")
	}
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if d.After(today) {
		return time.Time{}, "", fmt.Errorf("day %s is in the future (UTC)", d.Format(statsNoteDayLayout))
	}
	if d.Before(statsNoteEarliestDay) {
		return time.Time{}, "", fmt.Errorf("day %s is too far back", d.Format(statsNoteDayLayout))
	}
	if !utf8.ValidString(text) {
		return time.Time{}, "", fmt.Errorf("text is not valid UTF-8")
	}
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }), " ")
	text = strings.TrimSpace(text)
	for _, r := range text {
		if unicode.IsControl(r) {
			return time.Time{}, "", fmt.Errorf("text contains control characters")
		}
	}
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		return time.Time{}, "", fmt.Errorf("text is required")
	case n > maxStatsNoteRunes:
		return time.Time{}, "", fmt.Errorf("text is %d characters, the limit is %d", n, maxStatsNoteRunes)
	}
	return d, text, nil
}

// addStatsNoteOn inserts an already validated note.
func addStatsNoteOn(ctx context.Context, q pgxRunner, day time.Time, text, createdBy string) (StatsNote, error) {
	n, err := scanStatsNote(q.QueryRow(ctx, `
INSERT INTO server_stats_notes (day, text, created_by)
VALUES ($1, $2, $3)
RETURNING id, to_char(day, 'YYYY-MM-DD'), text, created_at, created_by`, day, text, createdBy))
	if err != nil {
		return StatsNote{}, fmt.Errorf("add stats note: %w", err)
	}
	return n, nil
}

// deleteStatsNoteOn removes one note and returns what it was, for the trail.
func deleteStatsNoteOn(ctx context.Context, q pgxRunner, id int64) (StatsNote, error) {
	n, err := scanStatsNote(q.QueryRow(ctx, `
DELETE FROM server_stats_notes WHERE id = $1
RETURNING id, to_char(day, 'YYYY-MM-DD'), text, created_at, created_by`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return StatsNote{}, errStatsNoteNotFound
	}
	if err != nil {
		return StatsNote{}, fmt.Errorf("delete stats note: %w", err)
	}
	return n, nil
}

// getStatsNoteOn reads one note; the delete dry run uses it to say what would go.
func getStatsNoteOn(ctx context.Context, q pgxRunner, id int64) (StatsNote, error) {
	n, err := scanStatsNote(q.QueryRow(ctx, `
SELECT id, to_char(day, 'YYYY-MM-DD'), text, created_at, created_by
FROM server_stats_notes WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return StatsNote{}, errStatsNoteNotFound
	}
	if err != nil {
		return StatsNote{}, fmt.Errorf("read stats note: %w", err)
	}
	return n, nil
}

// --- HTTP surface -----------------------------------------------------------

// handleDashboardNotesAPI lists the notes for the Overview's range picker
// (?range=30|90|365|all, like /api/dashboard/activity).
func (s *server) handleDashboardNotesAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	days, ok := parseActivityRange(r.URL.Query().Get("range"))
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "range must be 30, 90, 365 or all")
		return
	}
	notes, err := s.read.StatsNotes(r.Context(), days)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notes": notes})
}

// statsNoteActionRequest is the command envelope plus the note fields. Reason
// is optional here: the note text already says why, so a blank reason is
// filled in for the audit trail rather than refused.
type statsNoteActionRequest struct {
	CommandID string `json:"command_id"`
	Reason    string `json:"reason"`
	Confirm   bool   `json:"confirm"`
	ID        int64  `json:"id"`
	Day       string `json:"day"`
	Text      string `json:"text"`
}

func (s *server) decodeStatsNoteAction(w http.ResponseWriter, r *http.Request, body *statsNoteActionRequest) bool {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return false
	}
	if err := decodeJSON(r, body); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// handleAddStatsNoteAPI adds a note to a day; a dry run unless confirmed.
func (s *server) handleAddStatsNoteAPI(w http.ResponseWriter, r *http.Request) {
	var body statsNoteActionRequest
	if !s.decodeStatsNoteAction(w, r, &body) {
		return
	}
	const action = "add-stats-note"
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "Day note on " + strings.TrimSpace(body.Day)
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, reason, body.Confirm, "stats-note-add")
	params := map[string]any{"day": strings.TrimSpace(body.Day), "text": body.Text}

	fn := func(ctx context.Context, tx pgx.Tx) (admin.CommandResult, error) {
		day, text, err := validateStatsNote(body.Day, body.Text, time.Now())
		if err != nil {
			return admin.CommandResult{}, err
		}
		dayText := day.Format(statsNoteDayLayout)
		if meta.DryRun {
			return admin.CommandResult{
				Status:  "ok",
				DryRun:  true,
				Message: fmt.Sprintf("Would add a note to %s.", dayText),
				Details: map[string]any{"day": dayText, "text": text},
			}, nil
		}
		note, err := addStatsNoteOn(ctx, tx, day, text, meta.Actor)
		if err != nil {
			return admin.CommandResult{}, err
		}
		return admin.CommandResult{
			Status:  "ok",
			Message: fmt.Sprintf("Added a note to %s.", note.Day),
			Details: map[string]any{"id": note.ID, "day": note.Day, "text": note.Text},
		}, nil
	}
	result, err := s.runOperatorCommand(r.Context(), meta, action, params, "", fn)
	writeCommandResultAPI(w, result, err)
}

// handleDeleteStatsNoteAPI removes one note by id; a dry run unless confirmed.
func (s *server) handleDeleteStatsNoteAPI(w http.ResponseWriter, r *http.Request) {
	var body statsNoteActionRequest
	if !s.decodeStatsNoteAction(w, r, &body) {
		return
	}
	const action = "delete-stats-note"
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = fmt.Sprintf("Delete day note %d", body.ID)
	}
	meta := s.commandMetaFromAPI(r, body.CommandID, reason, body.Confirm, "stats-note-delete")
	params := map[string]any{"id": body.ID}

	fn := func(ctx context.Context, tx pgx.Tx) (admin.CommandResult, error) {
		if body.ID <= 0 {
			return admin.CommandResult{}, fmt.Errorf("id is required")
		}
		if meta.DryRun {
			note, err := getStatsNoteOn(ctx, tx, body.ID)
			if err != nil {
				return admin.CommandResult{}, err
			}
			return admin.CommandResult{
				Status:  "ok",
				DryRun:  true,
				Message: fmt.Sprintf("Would delete the note on %s.", note.Day),
				Details: map[string]any{"id": note.ID, "day": note.Day, "text": note.Text},
			}, nil
		}
		note, err := deleteStatsNoteOn(ctx, tx, body.ID)
		if err != nil {
			return admin.CommandResult{}, err
		}
		return admin.CommandResult{
			Status:  "ok",
			Message: fmt.Sprintf("Deleted the note on %s.", note.Day),
			// The deleted text stays in the trail: the note itself is gone.
			Details: map[string]any{"id": note.ID, "day": note.Day, "text": note.Text, "created_by": note.CreatedBy},
		}, nil
	}
	result, err := s.runOperatorCommand(r.Context(), meta, action, params, "", fn)
	writeCommandResultAPI(w, result, err)
}
