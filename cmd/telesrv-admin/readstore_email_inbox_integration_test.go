package main

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"
)

// Searching the accounts by an email lists every account whose signup or
// login email is the same inbox (Gmail dots, "+tag"), so the admin sees the
// accounts one person made from one inbox together. Read-only; gated on
// TELESRV_TEST_POSTGRES_DSN like the rest.
func TestReadStoreSearchAccountsBySameInbox(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	base := 3_800_000_000 + time.Now().UnixNano()%1_000_000
	local := "inbox" + suffix
	accounts := []struct {
		id     int64
		signup string
		login  string
	}{
		{base, "in.box" + suffix + "@gmail.com", ""},
		{base + 1, local + "+alt@googlemail.com", ""},
		{base + 2, "", "i.n.b.o.x" + suffix + "@gmail.com"},
		{base + 3, local + "@example.org", ""}, // another inbox
	}
	ids := make([]int64, 0, len(accounts))
	for _, a := range accounts {
		ids = append(ids, a.id)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM account_passwords WHERE user_id = ANY($1::bigint[])`, ids)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::bigint[])`, ids)
	})
	for i, a := range accounts {
		if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, signup_email, created_at, updated_at)
VALUES ($1, $1, $2, 'Inbox', '', '', $3, now(), now())`, a.id, fmt.Sprintf("1777%s%d", suffix, i), a.signup); err != nil {
			t.Fatalf("seed user: %v", err)
		}
		if a.login != "" {
			if _, err := pool.Exec(ctx, `INSERT INTO account_passwords (user_id, login_email) VALUES ($1, $2)`, a.id, a.login); err != nil {
				t.Fatalf("seed login email: %v", err)
			}
		}
	}

	found, _, err := store.SearchAccounts(ctx, local+"+whatever@gmail.com", AccountFilter{}, 0, 0, 50)
	if err != nil {
		t.Fatalf("SearchAccounts: %v", err)
	}
	var got []int64
	for _, row := range found {
		got = append(got, row.ID)
	}
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	want := []int64{base, base + 1, base + 2}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("search by inbox = %v, want %v", got, want)
	}
}
