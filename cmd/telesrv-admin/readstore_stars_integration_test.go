package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// The Stars ledger audit is hand-written SQL: prove the leaderboard order,
// its keyset cursor, the search widening (a drained balance is still found)
// and the per-account history against the real schema.
func TestReadStoreStarsLedger(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	base := 3_700_000_000 + time.Now().UnixNano()%1_000_000*10
	rich, poor, drained := base+1, base+2, base+3
	ids := []int64{rich, poor, drained}

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM stars_transactions WHERE user_id = ANY($1)`, ids)
		_, _ = pool.Exec(ctx, `DELETE FROM stars_balances WHERE user_id = ANY($1)`, ids)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, ids)
	})
	for i, id := range ids {
		if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, created_at, updated_at)
VALUES ($1, $1, $2, $3, '', '', now(), now())`, id, fmt.Sprintf("+1887%s%d", suffix, i), "Ledger"+suffix); err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	// Huge balances put the test rows at the top of whatever else the DB holds.
	balances := map[int64]int64{rich: 9_000_000_000_000, poor: 8_000_000_000_000, drained: 0}
	for id, bal := range balances {
		if _, err := pool.Exec(ctx, `INSERT INTO stars_balances (user_id, balance, granted) VALUES ($1, $2, true)`, id, bal); err != nil {
			t.Fatalf("seed balance: %v", err)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := pool.Exec(ctx, `
INSERT INTO stars_transactions (user_id, amount, reason, title, date) VALUES ($1, $2, 'adjust', 'Admin grant', $3)`,
			rich, 100+i, 1700000000+i); err != nil {
			t.Fatalf("seed txn: %v", err)
		}
	}

	page, hasMore, err := store.ListStarsTopAccounts(ctx, 0, 1, "", false)
	if err != nil || len(page) != 1 || page[0].UserID != rich || !hasMore || page[0].TxnCount != 3 {
		t.Fatalf("first page = %+v hasMore=%v err=%v", page, hasMore, err)
	}
	page, _, err = store.ListStarsTopAccounts(ctx, rich, 1, "", false)
	if err != nil || len(page) != 1 || page[0].UserID != poor {
		t.Fatalf("second page = %+v err=%v", page, err)
	}
	// No query: a zero balance is not on the leaderboard. A search finds it.
	all, _, err := store.ListStarsTopAccounts(ctx, 0, 200, "", false)
	if err != nil {
		t.Fatalf("leaderboard: %v", err)
	}
	for _, row := range all {
		if row.UserID == drained {
			t.Fatal("zero balance listed without a search")
		}
	}
	found, _, err := store.ListStarsTopAccounts(ctx, 0, 10, fmt.Sprint(drained), false)
	if err != nil || len(found) != 1 || found[0].UserID != drained {
		t.Fatalf("search by id = %+v err=%v", found, err)
	}

	account, entries, more, err := store.StarsAccountLedger(ctx, rich, 0, 2)
	if err != nil || account.Balance != balances[rich] || len(entries) != 2 || !more || entries[0].Amount != 102 {
		t.Fatalf("ledger = %+v %+v more=%v err=%v", account, entries, more, err)
	}
	_, older, more, err := store.StarsAccountLedger(ctx, rich, entries[1].ID, 2)
	if err != nil || len(older) != 1 || more || older[0].Amount != 100 {
		t.Fatalf("older ledger = %+v more=%v err=%v", older, more, err)
	}
	if _, _, _, err := store.StarsAccountLedger(ctx, base+9, 0, 10); !errors.Is(err, errReadNotFound) {
		t.Fatalf("missing account err = %v, want errReadNotFound", err)
	}
	if totals, err := store.StarsTotals(ctx); err != nil || totals.TotalBalance < balances[rich]+balances[poor] || totals.AdminCredited < 303 {
		t.Fatalf("totals = %+v err=%v", totals, err)
	}
}
