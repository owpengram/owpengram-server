package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The "All users" audience must move with exactly the accounts a broadcast
// snapshot would include: a real account counts, a bot and a deleted account
// do not. Gated on TELESRV_TEST_POSTGRES_DSN like the other read-store tests.
func TestReadStoreBroadcastSummaryAudience(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	before, err := store.BroadcastSummary(ctx)
	if err != nil {
		t.Fatalf("summary before: %v", err)
	}
	base := 3_710_000_000 + time.Now().UnixNano()%1_000_000
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::bigint[])`, []int64{base, base + 1, base + 2})
	})
	seed := []struct {
		id      int64
		bot     bool
		deleted bool
	}{{base, false, false}, {base + 1, true, false}, {base + 2, false, true}}
	for i, u := range seed {
		if u.deleted {
			// A deleted account is a tombstone: no phone or name, a deletion
			// source (users_deletion_state_check).
			if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, deleted_at, deletion_source, created_at, updated_at)
VALUES ($1, $1, '', '', now(), 'manual', now(), now())`, u.id); err != nil {
				t.Fatalf("seed deleted user %d: %v", u.id, err)
			}
			continue
		}
		if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, is_bot, created_at, updated_at)
VALUES ($1, $1, $2, 'B', $3, now(), now())`,
			u.id, fmt.Sprintf("+1886%s%d", suffix, i), u.bot); err != nil {
			t.Fatalf("seed user %d: %v", u.id, err)
		}
	}
	after, err := store.BroadcastSummary(ctx)
	if err != nil {
		t.Fatalf("summary after: %v", err)
	}
	if got := after.AllUsersAudience - before.AllUsersAudience; got != 1 {
		t.Fatalf("audience grew by %d, want 1 (bot and deleted account excluded)", got)
	}
}
