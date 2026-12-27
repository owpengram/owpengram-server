package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The reach shown before "Grant to everyone" must count what CreditAll
// credits: a new real account adds one, a bot and a deleted account do not.
func TestReadStoreStarsGrantAllReach(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	base := 3_710_000_000 + time.Now().UnixNano()%1_000_000*10
	human, bot, gone := base+1, base+2, base+3
	ids := []int64{human, bot, gone}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, ids)
	})

	before, err := store.StarsGrantAllReach(ctx)
	if err != nil {
		t.Fatalf("reach: %v", err)
	}
	for i, id := range ids {
		if id == gone {
			// A deleted account is a tombstone: no phone or name, a deletion
			// source (users_deletion_state_check).
			if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, deleted_at, deletion_source, created_at, updated_at)
VALUES ($1, $1, '', '', '', '', now(), 'manual', now(), now())`, id); err != nil {
				t.Fatalf("seed deleted user: %v", err)
			}
			continue
		}
		if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, is_bot, created_at, updated_at)
VALUES ($1, $1, $2, 'Reach', '', '', $3, now(), now())`,
			id, fmt.Sprintf("+1886%d%d", id%100000, i), id == bot); err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	after, err := store.StarsGrantAllReach(ctx)
	if err != nil {
		t.Fatalf("reach: %v", err)
	}
	if after-before != 1 {
		t.Fatalf("reach grew by %d, want 1 (only the real, live account)", after-before)
	}
}
