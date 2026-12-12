package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Deleted accounts (tombstones with deleted_at set) are out of the account
// total and out of "+N in 30 days", and are counted on their own; bots stay out
// of all three. Relative to a baseline, since the test database is shared.
func TestAccountTotalsExcludeDeletedIntegration(t *testing.T) {
	store, pool := verificationReadStore(t)
	srv := &server{read: store}
	ctx := context.Background()
	base := 3_700_000_000 + time.Now().UnixNano()%1_000_000
	ids := []int64{base, base + 1, base + 2, base + 3}
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
		}
	})

	before, err := store.CountAccountTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	seed := []struct {
		id      int64
		created time.Time
		deleted bool
		bot     bool
	}{
		// live, new
		{ids[0], now, false, false},
		// deleted today, created today
		{ids[1], now, true, false},
		// live, older than the 30-day window
		{ids[2], now.AddDate(0, 0, -60), false, false},
		// a bot: not an account
		{ids[3], now, false, true},
	}
	for _, u := range seed {
		if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, created_at, updated_at, is_bot)
VALUES ($1, $1, $2, 'Totals', '', '', $3, $3, $4)`,
			u.id, fmt.Sprintf("+1887%d", u.id%10_000_000), u.created, u.bot); err != nil {
			t.Fatalf("seed user %d: %v", u.id, err)
		}
		if !u.deleted {
			continue
		}
		// The same tombstone the account deletion writes
		// (internal/store/postgres/account_lifecycle.go), so the row passes
		// users_deletion_state_check.
		if _, err := pool.Exec(ctx, `
UPDATE users SET
  phone = '', first_name = '', last_name = '', username = '', country_code = '', about = '',
  verified = false, support = false, last_seen_at = 0,
  premium_expires_at = NULL, emoji_status_document_id = 0, emoji_status_until = 0,
  emoji_status_collectible_id = NULL, emoji_status_collectible = '{}'::jsonb,
  color_set = false, color = 0, color_background_emoji_id = 0,
  profile_color_set = false, profile_color = 0, profile_color_background_emoji_id = 0,
  birthday_day = 0, birthday_month = 0, birthday_year = 0, personal_channel_id = 0,
  deleted_at = $2, deletion_source = 'manual', deletion_reason = 'test',
  account_delete_at = NULL, updated_at = $2
WHERE id = $1`, u.id, now); err != nil {
			t.Fatalf("tombstone user %d: %v", u.id, err)
		}
	}

	after, err := store.CountAccountTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := (AccountTotals{Live: after.Live - before.Live, Deleted: after.Deleted - before.Deleted, NewLive: after.NewLive - before.NewLive}); got != (AccountTotals{Live: 2, Deleted: 1, NewLive: 1}) {
		t.Fatalf("totals moved by %+v, want live +2, deleted +1, new +1", got)
	}
	if n, err := store.CountAccounts(ctx); err != nil || n != after.Live {
		t.Fatalf("CountAccounts = %d, %v; want %d", n, err, after.Live)
	}
	counts, err := store.DashboardCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Users != after.Live || counts.DeletedUsers != after.Deleted || counts.NewUsers30 != after.NewLive {
		t.Fatalf("dashboard counts %+v, want %+v", counts, after)
	}

	rec := httptest.NewRecorder()
	srv.handleAccountsStatsAPI(rec, httptest.NewRequest(http.MethodGet, "/api/accounts/stats", nil))
	var stats struct {
		Total   int64 `json:"total"`
		Deleted int64 `json:"deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("GET /api/accounts/stats: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if stats.Total != after.Live || stats.Deleted != after.Deleted {
		t.Fatalf("accounts stats total=%d deleted=%d, want %d/%d", stats.Total, stats.Deleted, after.Live, after.Deleted)
	}
}
