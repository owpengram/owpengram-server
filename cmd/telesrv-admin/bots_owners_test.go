package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAttachBotOwnersNamesKnownOwnersOnly(t *testing.T) {
	rows := []BotRow{
		{ID: 10, OwnerUserID: 1},
		{ID: 11, OwnerUserID: 2},
		{ID: 12, OwnerUserID: 0},
		{ID: 13, OwnerUserID: 1},
	}
	if got := botOwnerIDs(rows); len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 1 {
		t.Fatalf("botOwnerIDs = %v, want [1 2 1] (no zero owner)", got)
	}
	attachBotOwners(rows, map[int64]botOwnerName{1: {FirstName: "Ann", LastName: "Lee", Username: "ann"}})
	if rows[0].OwnerFirstName != "Ann" || rows[0].OwnerLastName != "Lee" || rows[0].OwnerUsername != "ann" {
		t.Fatalf("owner 1 not attached to bot 10: %+v", rows[0])
	}
	if rows[3].OwnerFirstName != "Ann" {
		t.Fatalf("owner 1 not attached to bot 13: %+v", rows[3])
	}
	if rows[1].OwnerFirstName != "" || rows[2].OwnerFirstName != "" {
		t.Fatalf("unknown or missing owners must stay blank: %+v %+v", rows[1], rows[2])
	}
}

// BotOwnerNames is hand-written SQL; gated on TELESRV_TEST_POSTGRES_DSN like
// the other read-store integration tests.
func TestReadStoreBotOwnerNames(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	ownerID := 3_700_000_000 + time.Now().UnixNano()%1_000_000
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, ownerID)
	})
	if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, created_at, updated_at)
VALUES ($1, $2, $3, 'Owner', 'Person', $4, now(), now())`,
		ownerID, ownerID, "+1887"+suffix, "owner"+suffix); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	names, err := store.BotOwnerNames(ctx, []int64{ownerID, ownerID, 0, -5})
	if err != nil {
		t.Fatalf("BotOwnerNames: %v", err)
	}
	got, ok := names[ownerID]
	if !ok || got.FirstName != "Owner" || got.LastName != "Person" || got.Username != "owner"+suffix {
		t.Fatalf("owner = %+v (found %v)", got, ok)
	}
	if len(names) != 1 {
		t.Fatalf("expected exactly one owner, got %d", len(names))
	}
}
