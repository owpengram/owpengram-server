package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// seedConfirmedUserBacklog creates one signed-in user with events pts 1..n
// (pts_count 1, very old dates), every one of them confirmed by the user's
// only device -- the shape of the prod backlog retention has to work through.
func seedConfirmedUserBacklog(t *testing.T, ctx context.Context, n int) int64 {
	t.Helper()
	pool := testPool(t)
	var userID int64
	if err := pool.QueryRow(ctx, `
INSERT INTO users (access_hash, phone, first_name)
VALUES ($1, $2, 'retention-backlog')
RETURNING id`, time.Now().UnixNano(), fmt.Sprintf("+187%010d", time.Now().UnixNano()%10_000_000_000)).Scan(&userID); err != nil {
		t.Fatalf("insert backlog user: %v", err)
	}
	authKeyID := -userID
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pool.Exec(bg, "DELETE FROM user_update_events WHERE user_id = $1", userID)
		_, _ = pool.Exec(bg, "DELETE FROM user_update_retention WHERE user_id = $1", userID)
		_, _ = pool.Exec(bg, "DELETE FROM update_states WHERE auth_key_id = $1", authKeyID)
		_, _ = pool.Exec(bg, "DELETE FROM authorizations WHERE auth_key_id = $1", authKeyID)
		_, _ = pool.Exec(bg, "DELETE FROM auth_keys WHERE auth_key_id = $1", authKeyID)
		_, _ = pool.Exec(bg, "DELETE FROM user_update_watermarks WHERE user_id = $1", userID)
		_, _ = pool.Exec(bg, "DELETE FROM users WHERE id = $1", userID)
	})
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO auth_keys (auth_key_id, body, server_salt, expires_at) VALUES ($1, decode(repeat('00', 256), 'hex'), 0, 0)`, []any{authKeyID}},
		{`INSERT INTO authorizations (auth_key_id, user_id) VALUES ($1, $2)`, []any{authKeyID, userID}},
		{`INSERT INTO user_update_watermarks (user_id, contiguous_pts) VALUES ($1, $2)`, []any{userID, n}},
		{`INSERT INTO update_states (auth_key_id, user_id, pts, observed_pts) VALUES ($1, $2, $3, $3)`, []any{authKeyID, userID, n}},
		{`INSERT INTO user_update_events (user_id, pts, pts_count, date, event_type)
SELECT $1, g, 1, 1, 'noop' FROM generate_series(1, $2::int) AS g`, []any{userID, n}},
	} {
		if _, err := pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed backlog: %v", err)
		}
	}
	return userID
}

func backlogState(t *testing.T, ctx context.Context, userID int64) (rows, floor int) {
	t.Helper()
	if err := testPool(t).QueryRow(ctx, `
SELECT
  (SELECT count(*) FROM user_update_events WHERE user_id = $1)::int,
  COALESCE((SELECT retained_through_pts FROM user_update_retention WHERE user_id = $1), 0)::int`, userID).Scan(&rows, &floor); err != nil {
		t.Fatalf("load backlog state: %v", err)
	}
	return rows, floor
}

// A backlog larger than one transaction is worked through in several short
// transactions, a call stops at its limit, and the next call carries on from
// the stored floor -- which is all a restart needs to lose nothing.
func TestUserUpdateRetentionWorksThroughBacklogInBatchesPostgres(t *testing.T) {
	ctx := context.Background()
	pause := userUpdateRetentionPause
	userUpdateRetentionPause = func(time.Duration) time.Duration { return 0 }
	t.Cleanup(func() { userUpdateRetentionPause = pause })

	const total = 2500
	userID := seedConfirmedUserBacklog(t, ctx, total)
	events := NewUpdateEventStore(testPool(t))

	// First call: limit 1200 -> one full transaction plus a partial one.
	deleted, err := events.DeleteConfirmedPrefix(ctx, time.Second, 1200)
	if err != nil || deleted != 1200 {
		t.Fatalf("first pass = %d/%v, want 1200/nil", deleted, err)
	}
	if rows, floor := backlogState(t, ctx, userID); rows != total-1200 || floor != 1200 {
		t.Fatalf("after first pass rows/floor = %d/%d, want %d/1200", rows, floor, total-1200)
	}

	// A fresh store (as after a restart) resumes from the floor.
	deleted, err = NewUpdateEventStore(testPool(t)).DeleteConfirmedPrefix(ctx, time.Second, 10000)
	if err != nil || deleted < total-1200 {
		t.Fatalf("second pass = %d/%v, want at least %d/nil", deleted, err, total-1200)
	}
	if rows, floor := backlogState(t, ctx, userID); rows != 0 || floor != total {
		t.Fatalf("after second pass rows/floor = %d/%d, want 0/%d", rows, floor, total)
	}
}

// A live transaction holding the user's watermark row wins: retention gives
// that user up for the pass (lock_timeout) instead of failing or waiting.
func TestUserUpdateRetentionSkipsUserHeldByLiveTransactionPostgres(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	userID := seedConfirmedUserBacklog(t, ctx, 10)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin holder: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM user_update_watermarks WHERE user_id = $1 FOR UPDATE`, userID); err != nil {
		t.Fatalf("hold watermark: %v", err)
	}

	started := time.Now()
	if _, err := NewUpdateEventStore(pool).DeleteConfirmedPrefix(ctx, time.Second, 10000); err != nil {
		t.Fatalf("retention with a held user failed: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatalf("retention waited %v on a held row", elapsed)
	}
	if rows, floor := backlogState(t, ctx, userID); rows != 10 || floor != 0 {
		t.Fatalf("held user rows/floor = %d/%d, want 10/0 untouched", rows, floor)
	}

	_ = tx.Rollback(ctx)
	deleted, err := NewUpdateEventStore(pool).DeleteConfirmedPrefix(ctx, time.Second, 10000)
	if err != nil || deleted < 10 {
		t.Fatalf("after release = %d/%v, want the user's 10 deleted", deleted, err)
	}
	if rows, _ := backlogState(t, ctx, userID); rows != 0 {
		t.Fatalf("released user rows = %d, want 0", rows)
	}
}
