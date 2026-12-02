package serverstats

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/store/postgres"
)

// testPool connects to TELESRV_TEST_POSTGRES_DSN (migrated to the latest
// schema); without it the test is skipped.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TELESRV_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TELESRV_TEST_POSTGRES_DSN to run postgres integration test")
	}
	parsed, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TELESRV_TEST_POSTGRES_DSN: %v", err)
	}
	if !strings.Contains(strings.ToLower(parsed.ConnConfig.Database), "test") {
		t.Fatalf("TELESRV_TEST_POSTGRES_DSN must name a dedicated test database, got %q", parsed.ConnConfig.Database)
	}
	if err := postgres.Migrate(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := postgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", strings.TrimSpace(sql), err)
	}
}

func TestCollectorBackfillSampleAndCalls(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	for _, table := range []string{"server_stats_daily", "server_stats_active_users", "server_stats_online_samples"} {
		mustExec(t, pool, "DELETE FROM "+table)
	}

	now := time.Date(2030, 3, 10, 12, 30, 0, 0, time.UTC)
	yesterday := now.AddDate(0, 0, -1)
	const base = int64(9_100_000_000)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM private_messages WHERE sender_user_id BETWEEN $1 AND $2", base, base+99)
		_, _ = pool.Exec(ctx, "DELETE FROM channel_messages WHERE sender_user_id BETWEEN $1 AND $2", base, base+99)
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE creator_user_id BETWEEN $1 AND $2", base, base+99)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id BETWEEN $1 AND $2", base, base+99)
	})

	// Two accounts made yesterday, one today, one bot today. Account 1 is
	// online now, account 2 was last seen yesterday evening.
	user := func(id int64, created time.Time, lastSeen time.Time, bot bool) {
		mustExec(t, pool, `INSERT INTO users (id, access_hash, phone, created_at, last_seen_at, is_bot) VALUES ($1, 1, $2, $3, $4, $5)`,
			id, fmt.Sprintf("+99%d", id), created, lastSeen.Unix(), bot)
	}
	user(base+1, yesterday, now.Add(-time.Minute), false)
	user(base+2, yesterday, yesterday.Add(8*time.Hour), false)
	user(base+3, now.Add(-time.Hour), now.Add(-time.Hour), false)
	user(base+4, now.Add(-time.Hour), time.Unix(0, 0), true)

	mustExec(t, pool, `INSERT INTO channels (id, access_hash, creator_user_id, title, date, megagroup, created_at) VALUES ($1, 1, $2, 'g', 0, true, $3)`,
		base+50, base+1, now.Add(-time.Hour))
	mustExec(t, pool, `INSERT INTO channels (id, access_hash, creator_user_id, title, date, broadcast, created_at) VALUES ($1, 1, $2, 'c', 0, true, $3)`,
		base+51, base+1, yesterday)
	for i := int64(0); i < 3; i++ {
		mustExec(t, pool, `INSERT INTO private_messages (id, sender_user_id, recipient_user_id, message_date, body) VALUES ($1, $2, $3, $4, 'hi')`,
			base+60+i, base+1, base+2, now.Add(-time.Duration(i)*time.Minute).Unix())
	}
	mustExec(t, pool, `INSERT INTO channel_messages (channel_id, id, sender_user_id, from_peer_id, message_date, pts, body) VALUES ($1, 1, $2, $2, $3, 1, 'hi')`,
		base+50, base+1, now.Unix())
	mustExec(t, pool, `INSERT INTO channel_messages (channel_id, id, sender_user_id, from_peer_id, message_date, pts, body) VALUES ($1, 1, $2, $2, $3, 1, 'hi')`,
		base+51, base+1, yesterday.Unix())

	c := NewCollector(pool, zaptest.NewLogger(t))
	c.now = func() time.Time { return now }
	// The test database may hold other rows; count only the fixture's days.
	if err := c.rollup(ctx, dayStart(yesterday), dayStart(now).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	RecordCallStarted()
	RecordCallStarted()
	RecordCallAnswered()
	c.tick(ctx, false)

	type row struct {
		peak, active                     *int64
		accounts, bots, groups, channels int64
		private, group, posts            int64
		calls, answered                  *int64
	}
	read := func(day time.Time) row {
		t.Helper()
		var r row
		if err := pool.QueryRow(ctx, `
SELECT peak_online, active_users, new_accounts, new_bots, new_groups, new_channels,
       private_messages, group_messages, channel_posts, calls, calls_answered
FROM server_stats_daily WHERE day = $1`, dayStart(day)).Scan(
			&r.peak, &r.active, &r.accounts, &r.bots, &r.groups, &r.channels,
			&r.private, &r.group, &r.posts, &r.calls, &r.answered); err != nil {
			t.Fatalf("read %s: %v", day.Format(time.DateOnly), err)
		}
		return r
	}
	val := func(p *int64) int64 {
		if p == nil {
			return -1
		}
		return *p
	}

	today := read(now)
	if today.accounts != 1 || today.bots != 1 || today.groups != 1 || today.channels != 0 {
		t.Fatalf("today sign-ups: %+v", today)
	}
	if today.private != 3 || today.group != 1 || today.posts != 0 {
		t.Fatalf("today messages: private=%d group=%d posts=%d", today.private, today.group, today.posts)
	}
	if val(today.peak) < 1 {
		t.Fatalf("today peak online = %d, want >= 1 (account 1 is online)", val(today.peak))
	}
	if val(today.active) < 2 {
		t.Fatalf("today active = %d, want >= 2 (accounts 1 and 3)", val(today.active))
	}
	if val(today.calls) != 2 || val(today.answered) != 1 {
		t.Fatalf("today calls = %d/%d, want 2/1", val(today.calls), val(today.answered))
	}

	prev := read(yesterday)
	if prev.accounts != 2 || prev.channels != 1 || prev.posts != 1 {
		t.Fatalf("yesterday: %+v", prev)
	}
	if val(prev.active) < 1 {
		t.Fatalf("yesterday active = %d, want >= 1 (account 2)", val(prev.active))
	}

	// A lower sample later in the day keeps the peak.
	mustExec(t, pool, `UPDATE users SET last_seen_at = 0 WHERE id BETWEEN $1 AND $2`, base, base+99)
	peakBefore := val(today.peak)
	c.tick(ctx, false)
	if got := val(read(now).peak); got != peakBefore {
		t.Fatalf("peak dropped from %d to %d", peakBefore, got)
	}

	// Rolling up again does not touch the sampled columns.
	if err := c.rollup(ctx, dayStart(now), dayStart(now).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if after := read(now); val(after.peak) != peakBefore || val(after.calls) != 2 {
		t.Fatalf("rollup clobbered sampled columns: peak=%d calls=%d", val(after.peak), val(after.calls))
	}

	var samples int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM server_stats_online_samples`).Scan(&samples); err != nil || samples != 1 {
		t.Fatalf("online samples = %d (%v), want 1 (both ticks in the same minute)", samples, err)
	}
}
