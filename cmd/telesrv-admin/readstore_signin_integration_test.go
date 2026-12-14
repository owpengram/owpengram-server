package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// An email-signup account's phone is a stand-in, so the panel must carry its
// signup email everywhere it shows an account, find it by that email, and
// count it apart from phone accounts. Gated on TELESRV_TEST_POSTGRES_DSN like
// the rest.
func TestReadStoreEmailSignupAccounts(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	emailID := 3_700_000_000 + time.Now().UnixNano()%1_000_000
	phoneID := emailID + 1
	email := "signup" + suffix + "@example.com"

	before, err := store.SignInAccountCounts(ctx)
	if err != nil {
		t.Fatalf("SignInAccountCounts: %v", err)
	}

	t.Cleanup(func() {
		for _, id := range []int64{emailID, phoneID} {
			_, _ = pool.Exec(ctx, `DELETE FROM authorizations WHERE user_id=$1`, id)
			_, _ = pool.Exec(ctx, `DELETE FROM auth_keys WHERE auth_key_id=$1`, id)
			_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, id)
		}
	})
	if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, signup_email, created_at, updated_at)
VALUES ($1, $1, $2, 'Mailer', '', '', $3, now(), now())`, emailID, "888"+suffix, email); err != nil {
		t.Fatalf("seed email user: %v", err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO users (id, access_hash, phone, first_name, last_name, username, created_at, updated_at)
VALUES ($1, $1, $2, 'Caller', '', '', now(), now())`, phoneID, "1555"+suffix); err != nil {
		t.Fatalf("seed phone user: %v", err)
	}
	for _, id := range []int64{emailID, phoneID} {
		if _, err := pool.Exec(ctx, `INSERT INTO auth_keys (auth_key_id, body, server_salt) VALUES ($1, '\x00', 0)`, id); err != nil {
			t.Fatalf("seed auth key: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO authorizations (user_id, auth_key_id, created_at, active_at) VALUES ($1, $1, now(), now())`, id); err != nil {
			t.Fatalf("seed authorization: %v", err)
		}
	}

	found, _, err := store.SearchAccounts(ctx, "SIGNUP"+suffix, AccountFilter{}, 0, 0, 20)
	if err != nil {
		t.Fatalf("SearchAccounts: %v", err)
	}
	if len(found) != 1 || found[0].ID != emailID || found[0].SignupEmail != email {
		t.Fatalf("search by email = %+v, want the email account with SignupEmail %q", found, email)
	}

	listed, _, err := store.ListAccounts(ctx, AccountFilter{HasEmail: true}, 0, 0, 200)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	var sawEmail, sawPhone bool
	for _, row := range listed {
		sawEmail = sawEmail || (row.ID == emailID && row.SignupEmail == email)
		sawPhone = sawPhone || row.ID == phoneID
	}
	if !sawEmail || sawPhone {
		t.Fatalf("has-email filter: email account listed=%v, phone account listed=%v", sawEmail, sawPhone)
	}

	detail, err := store.AccountDetail(ctx, emailID)
	if err != nil {
		t.Fatalf("AccountDetail: %v", err)
	}
	if detail.Account.SignupEmail != email {
		t.Fatalf("detail SignupEmail = %q, want %q", detail.Account.SignupEmail, email)
	}

	if got, ok, err := store.AccountSignupEmail(ctx, emailID); err != nil || !ok || got != email {
		t.Fatalf("AccountSignupEmail(email) = %q, %v, %v", got, ok, err)
	}
	if got, ok, err := store.AccountSignupEmail(ctx, phoneID); err != nil || !ok || got != "" {
		t.Fatalf("AccountSignupEmail(phone) = %q, %v, %v", got, ok, err)
	}
	if _, ok, err := store.AccountSignupEmail(ctx, phoneID+1_000_000_000); err != nil || ok {
		t.Fatalf("AccountSignupEmail(missing) found=%v err=%v", ok, err)
	}

	after, err := store.SignInAccountCounts(ctx)
	if err != nil {
		t.Fatalf("SignInAccountCounts: %v", err)
	}
	if after.Accounts-before.Accounts != 2 || after.EmailSignup-before.EmailSignup != 1 || after.PhoneOnly-before.PhoneOnly != 1 {
		t.Fatalf("counts before %+v after %+v: want +2 accounts, +1 email, +1 phone-only", before, after)
	}
}
