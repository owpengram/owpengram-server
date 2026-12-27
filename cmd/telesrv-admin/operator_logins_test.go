package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Without a database the login bookkeeping is a no-op, never an error: a
// panel without a read store still signs operators in.
func TestOperatorLoginWithoutStore(t *testing.T) {
	var store *readStore
	if err := store.recordOperatorLogin(context.Background(), breakGlassUsername, 0); err != nil {
		t.Fatalf("record: %v", err)
	}
	at, err := store.operatorLastLogin(context.Background(), breakGlassUsername)
	if err != nil || at != nil {
		t.Fatalf("last login = %v, %v; want nil, nil", at, err)
	}
}

// The built-in operator's sign-in is stored and read back; a named operator's
// goes to its admin_console_users row.
func TestOperatorLoginRecorded(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	name := fmt.Sprintf("builtin-test-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admin_operator_logins WHERE username = $1`, name) })

	if at, err := store.operatorLastLogin(ctx, name); err != nil || at != nil {
		t.Fatalf("before login: %v, %v; want nil, nil", at, err)
	}
	before := time.Now().Add(-time.Minute)
	if err := store.recordOperatorLogin(ctx, name, 0); err != nil {
		t.Fatalf("record: %v", err)
	}
	at, err := store.operatorLastLogin(ctx, name)
	if err != nil || at == nil || at.Before(before) {
		t.Fatalf("after login: %v, %v", at, err)
	}

	user, err := createAdminConsoleUserOn(ctx, pool, fmt.Sprintf("op%d", time.Now().UnixNano()%1e9), "pw-for-test", nil, true)
	if err != nil {
		t.Fatalf("create operator: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admin_console_users WHERE id = $1`, user.ID) })
	if err := store.recordOperatorLogin(ctx, user.Username, user.ID); err != nil {
		t.Fatalf("record named: %v", err)
	}
	var last *time.Time
	if err := pool.QueryRow(ctx, `SELECT last_login_at FROM admin_console_users WHERE id = $1`, user.ID).Scan(&last); err != nil || last == nil {
		t.Fatalf("named last_login_at = %v, %v", last, err)
	}
}
