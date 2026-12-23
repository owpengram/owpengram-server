package publicstats

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"telesrv/internal/domain"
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

// The source counts people, not accounts: deleted, frozen, bot and system
// accounts stay out, and so do their messages. The database may hold other
// rows, so the test compares the counts before and after its own.
func TestPostgresSourceCountsOnlyPeople(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", strings.TrimSpace(sql), err)
		}
	}
	const base = int64(9_200_000_000)
	cleanup := func() {
		_, _ = pool.Exec(ctx, "DELETE FROM private_messages WHERE sender_user_id BETWEEN $1 AND $2 OR (sender_user_id = $3 AND recipient_user_id BETWEEN $1 AND $2)", base, base+99, domain.OfficialSystemUserID)
		_, _ = pool.Exec(ctx, "DELETE FROM channel_messages WHERE sender_user_id BETWEEN $1 AND $2", base, base+99)
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE creator_user_id BETWEEN $1 AND $2", base, base+99)
		_, _ = pool.Exec(ctx, "DELETE FROM account_restrictions WHERE user_id BETWEEN $1 AND $2", base, base+99)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id BETWEEN $1 AND $2", base, base+99)
	}
	cleanup()
	t.Cleanup(cleanup)

	src := NewPostgresSource(pool)
	now := time.Now()
	before, err := src.PublicCounts(ctx, now)
	if err != nil {
		t.Fatalf("PublicCounts: %v", err)
	}

	user := func(id int64, lastSeen time.Time, bot bool) {
		exec(`INSERT INTO users (id, access_hash, phone, created_at, last_seen_at, is_bot) VALUES ($1, 1, $2, $3, $4, $5)`,
			id, fmt.Sprintf("+99%d", id), now.Add(-time.Hour), lastSeen.Unix(), bot)
	}
	user(base+1, now.Add(-time.Minute), false) // person, online
	user(base+2, now.Add(-time.Hour), false)   // person, offline
	user(base+3, now.Add(-time.Minute), true)  // bot, online
	user(base+4, now.Add(-time.Minute), false) // deleted
	user(base+5, now.Add(-time.Minute), false) // frozen
	user(base+6, now.Add(-time.Minute), false) // was frozen, freeze lifted
	exec(`UPDATE users SET deleted_at = now(), deletion_source = 'manual', phone = '', last_seen_at = 0 WHERE id = $1`, base+4)
	exec(`INSERT INTO account_restrictions (user_id, frozen, frozen_since, frozen_until, appeal_url) VALUES ($1, true, now(), now() + interval '7 days', 'https://example.test/appeal')`, base+5)
	exec(`INSERT INTO account_restrictions (user_id, frozen) VALUES ($1, false)`, base+6)

	msg := func(id, from, to int64, at time.Time) {
		exec(`INSERT INTO private_messages (id, sender_user_id, recipient_user_id, message_date, body) VALUES ($1, $2, $3, $4, 'hi')`,
			id, from, to, at.Unix())
	}
	msg(base+60, base+1, base+2, now.Add(-time.Minute))                      // counts
	msg(base+61, base+2, base+1, now.Add(-23*time.Hour))                     // counts
	msg(base+62, base+1, base+2, now.Add(-25*time.Hour))                     // too old
	msg(base+63, base+3, base+1, now.Add(-time.Minute))                      // from a bot
	msg(base+64, domain.OfficialSystemUserID, base+1, now.Add(-time.Minute)) // login code
	exec(`INSERT INTO channels (id, access_hash, creator_user_id, title, date, megagroup, created_at) VALUES ($1, 1, $2, 'g', 0, true, now())`, base+50, base+1)
	exec(`INSERT INTO channel_messages (channel_id, id, sender_user_id, from_peer_id, message_date, pts, body) VALUES ($1, 1, $2, $2, $3, 1, 'hi')`, base+50, base+1, now.Unix())
	exec(`INSERT INTO channel_messages (channel_id, id, sender_user_id, from_peer_id, message_date, pts, body, deleted) VALUES ($1, 2, $2, $2, $3, 2, 'gone', true)`, base+50, base+1, now.Unix())
	exec(`INSERT INTO channel_messages (channel_id, id, sender_user_id, from_peer_id, message_date, pts, action) VALUES ($1, 3, $2, $2, $3, 3, '{"type":"chat_create"}')`, base+50, base+1, now.Unix())

	after, err := src.PublicCounts(ctx, now)
	if err != nil {
		t.Fatalf("PublicCounts: %v", err)
	}
	if got := after.Users - before.Users; got != 3 {
		t.Errorf("people added = %d, want 3 (online, offline, freeze lifted)", got)
	}
	if got := after.OnlineNow - before.OnlineNow; got != 2 {
		t.Errorf("online added = %d, want 2", got)
	}
	if got := after.Messages24h - before.Messages24h; got != 3 {
		t.Errorf("messages added = %d, want 3 (two private, one group)", got)
	}
	if after.FirstAccount.IsZero() {
		t.Error("FirstAccount is zero with accounts present")
	}
}
