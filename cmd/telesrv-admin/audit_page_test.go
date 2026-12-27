package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func queryOf(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestParseAuditPageFilterDatesAndPaging(t *testing.T) {
	f, err := parseAuditPageFilter(queryOf(map[string]string{
		"from": "2026-12-01", "to": "2026-12-26", "before_id": "500", "limit": "50", "actor": " anna ",
	}), 200)
	if err != nil {
		t.Fatal(err)
	}
	if !f.From.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("from = %v", f.From)
	}
	// "to" as a day covers that whole day.
	if !f.To.Equal(time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("to = %v", f.To)
	}
	if f.BeforeID != 500 || f.Limit != 50 || f.Actor != "anna" {
		t.Fatalf("got %+v", f)
	}
	// A single day is a valid range.
	if _, err := parseAuditPageFilter(queryOf(map[string]string{"from": "2026-12-26", "to": "2026-12-26"}), 200); err != nil {
		t.Fatalf("one-day range: %v", err)
	}
}

func TestParseAuditPageFilterRejectsBadInput(t *testing.T) {
	for name, q := range map[string]map[string]string{
		"bad date":       {"from": "26.12.2026"},
		"reversed range": {"from": "2026-12-26", "to": "2026-12-01"},
		"bad before_id":  {"before_id": "x"},
		"bad limit":      {"limit": "0"},
	} {
		if _, err := parseAuditPageFilter(queryOf(q), 200); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	f, err := parseAuditPageFilter(queryOf(map[string]string{"limit": "5000"}), 200)
	if err != nil || f.Limit != 200 {
		t.Fatalf("limit must be capped at 200, got %d %v", f.Limit, err)
	}
}

// Paging walks every row exactly once, newest first, and the date range is
// applied. Needs TELESRV_TEST_POSTGRES_DSN like the other readstore tests.
func TestReadStoreAuditLogsPageWalksAllRows(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	actor := "Paging_Operator_" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_audit_logs WHERE actor = $1`, actor)
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_commands WHERE actor = $1`, actor)
	})
	old := time.Date(2020, 1, 15, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		at, request := time.Now(), "{}"
		if i == 0 {
			// The old row is also the one opened in silent private-view mode.
			at, request = old, `{"silent": true}`
		}
		commandID := fmt.Sprintf("audit-page-%s-%d", suffix, i)
		if _, err := pool.Exec(ctx, `
INSERT INTO admin_commands (command_id, actor, action, reason, status, completed_at)
VALUES ($1, $2, 'test.page', 'test', 'completed', now())`, commandID, actor); err != nil {
			t.Fatalf("seed admin command: %v", err)
		}
		if _, err := pool.Exec(ctx, `
INSERT INTO admin_audit_logs (
	command_id, actor, action, target_user_id, target_peer_type, target_peer_id,
	dry_run, reason, request, result, status, error, created_at
) VALUES ($1, $2, 'test.page', 0, '', 0, false, 'test', $4::jsonb, '{}', 'completed', '', $3)`,
			commandID, actor, at, request); err != nil {
			t.Fatalf("seed audit row: %v", err)
		}
	}

	seen := map[int64]bool{}
	var before int64
	for pages := 0; pages < 10; pages++ {
		rows, more, err := store.auditLogsPage(ctx, auditPageFilter{Actor: actor, Limit: 2, BeforeID: before})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if seen[r.ID] {
				t.Fatalf("row %d returned twice", r.ID)
			}
			if before != 0 && r.ID >= before {
				t.Fatalf("row %d is not older than the cursor %d", r.ID, before)
			}
			seen[r.ID] = true
			if wantSilent := r.CreatedAt.Year() == 2020; r.Silent != wantSilent {
				t.Fatalf("row %d silent = %v, want %v", r.ID, r.Silent, wantSilent)
			}
		}
		if !more {
			break
		}
		before = rows[len(rows)-1].ID
	}
	if len(seen) != 5 {
		t.Fatalf("paging saw %d rows, want 5", len(seen))
	}

	rows, _, err := store.auditLogsPage(ctx, auditPageFilter{Actor: actor, Limit: 50,
		From: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("date range matched %d rows, want 1", len(rows))
	}
}
