package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Day notes end to end against Postgres: the dry run writes nothing, an
// executed add stores the note with its author and leaves an audit row, the
// list follows the range picker, and delete removes exactly one note.
func TestStatsNotesIntegration(t *testing.T) {
	store, pool := verificationReadStore(t)
	srv := &server{read: store}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM server_stats_notes`); err != nil {
		t.Fatal(err)
	}
	var commandIDs []string
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM server_stats_notes`)
		for _, id := range commandIDs {
			_, _ = pool.Exec(context.Background(), `DELETE FROM admin_audit_logs WHERE command_id = $1`, id)
			_, _ = pool.Exec(context.Background(), `DELETE FROM admin_commands WHERE command_id = $1`, id)
		}
	})

	post := func(handler http.HandlerFunc, path string, body map[string]any) (int, map[string]any) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
		req = req.WithContext(context.WithValue(req.Context(), actorKey{}, "notes-operator"))
		rec := httptest.NewRecorder()
		handler(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if id, _ := out["command_id"].(string); id != "" {
			commandIDs = append(commandIDs, id)
		}
		return rec.Code, out
	}
	count := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM server_stats_notes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	today := time.Now().UTC().Format(statsNoteDayLayout)
	old := time.Now().UTC().AddDate(0, 0, -40).Format(statsNoteDayLayout)

	// Dry run: validated and described, nothing stored.
	code, out := post(srv.handleAddStatsNoteAPI, "/api/actions/add-stats-note", map[string]any{
		"day": today, "text": "User count corrected after abuse cleanup",
	})
	if code != http.StatusOK || out["dry_run"] != true || count() != 0 {
		t.Fatalf("dry run: code=%d body=%+v rows=%d", code, out, count())
	}

	// Executed adds: two notes on today (several per day are allowed), one 40 days back.
	for _, n := range []struct{ day, text string }{
		{today, "User count corrected after abuse cleanup"},
		{today, "338 accounts deleted"},
		{old, "Old note"},
	} {
		code, out := post(srv.handleAddStatsNoteAPI, "/api/actions/add-stats-note", map[string]any{
			"day": n.day, "text": n.text, "confirm": true,
		})
		if code != http.StatusOK || out["status"] != "completed" || out["dry_run"] == true {
			t.Fatalf("add %q: code=%d body=%+v", n.text, code, out)
		}
	}
	if count() != 3 {
		t.Fatalf("rows after adds = %d, want 3", count())
	}

	// Invalid input fails without storing anything.
	if code, out := post(srv.handleAddStatsNoteAPI, "/api/actions/add-stats-note", map[string]any{
		"day": today, "text": strings.Repeat("x", maxStatsNoteRunes+1), "confirm": true,
	}); code == http.StatusOK || !strings.Contains(fmtAny(out["error"]), "limit") {
		t.Fatalf("over-long note: code=%d body=%+v", code, out)
	}
	if code, _ := post(srv.handleAddStatsNoteAPI, "/api/actions/add-stats-note", map[string]any{
		"day": time.Now().UTC().AddDate(0, 0, 2).Format(statsNoteDayLayout), "text": "future", "confirm": true,
	}); code == http.StatusOK {
		t.Fatalf("future day accepted")
	}
	if count() != 3 {
		t.Fatalf("rows after rejected adds = %d, want 3", count())
	}

	month, err := store.StatsNotes(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(month) != 2 || month[0].Text != "User count corrected after abuse cleanup" || month[1].Text != "338 accounts deleted" ||
		month[0].Day != today || month[0].CreatedBy != "notes-operator" || month[0].CreatedAt == "" {
		t.Fatalf("30-day notes: %+v", month)
	}
	all, err := store.StatsNotes(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].Day != old {
		t.Fatalf("all notes: %+v", all)
	}

	// The list endpoint answers with the range picker's values.
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/notes?range=90", nil)
	rec := httptest.NewRecorder()
	srv.handleDashboardNotesAPI(rec, req)
	var listed struct {
		Notes []StatsNote `json:"notes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || rec.Code != http.StatusOK || len(listed.Notes) != 3 {
		t.Fatalf("GET notes?range=90: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.handleDashboardNotesAPI(rec, httptest.NewRequest(http.MethodGet, "/api/dashboard/notes?range=7", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET notes?range=7: code=%d, want 400", rec.Code)
	}

	// Every executed add left an audit row naming the operator.
	var audited int
	if err := pool.QueryRow(ctx, `
SELECT count(*) FROM admin_audit_logs
WHERE action = 'add-stats-note' AND actor = 'notes-operator' AND status = 'completed' AND NOT dry_run
  AND command_id = ANY($1::text[])`, commandIDs).Scan(&audited); err != nil {
		t.Fatal(err)
	}
	if audited != 3 {
		t.Fatalf("audited adds = %d, want 3", audited)
	}

	// Delete: dry run keeps it, execution removes exactly that note.
	target := month[1].ID
	if code, out := post(srv.handleDeleteStatsNoteAPI, "/api/actions/delete-stats-note", map[string]any{"id": target}); code != http.StatusOK || out["dry_run"] != true || count() != 3 {
		t.Fatalf("delete dry run: code=%d body=%+v rows=%d", code, out, count())
	}
	if code, out := post(srv.handleDeleteStatsNoteAPI, "/api/actions/delete-stats-note", map[string]any{"id": target, "confirm": true}); code != http.StatusOK || out["status"] != "completed" {
		t.Fatalf("delete: code=%d body=%+v", code, out)
	}
	left, err := store.StatsNotes(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 2 || left[0].Day != old || left[1].ID != month[0].ID {
		t.Fatalf("after delete: %+v", left)
	}
	if code, _ := post(srv.handleDeleteStatsNoteAPI, "/api/actions/delete-stats-note", map[string]any{"id": target, "confirm": true}); code == http.StatusOK {
		t.Fatalf("deleting a missing note succeeded")
	}
}

func fmtAny(v any) string {
	s, _ := v.(string)
	return s
}
