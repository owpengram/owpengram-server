package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// The global Audit log page searches as the operator types, so its actor and
// action filters have to match part of the value, ignoring case, and treat a
// typed % or _ as a plain character. Hand-written SQL, so only the real schema
// can prove it. Gated on TELESRV_TEST_POSTGRES_DSN like the rest.
func TestReadStoreAuditLogsGlobalMatchesPartOfActorAndAction(t *testing.T) {
	store, pool := verificationReadStore(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	actor := "Partial_Operator_" + suffix
	rows := []struct {
		action string
		status string
	}{
		{action: "gift.update_" + suffix, status: "completed"},
		{action: "gift.delete_" + suffix, status: "failed"},
		{action: "broadcast.send_" + suffix, status: "completed"},
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_audit_logs WHERE actor = $1`, actor)
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_commands WHERE actor = $1`, actor)
	})
	for i, row := range rows {
		// Every audit row belongs to a command, as the command runner writes them.
		commandID := fmt.Sprintf("audit-partial-%s-%d", suffix, i)
		if _, err := pool.Exec(ctx, `
INSERT INTO admin_commands (command_id, actor, action, reason, status, completed_at)
VALUES ($1, $2, $3, 'test', $4, now())`, commandID, actor, row.action, row.status); err != nil {
			t.Fatalf("seed admin command: %v", err)
		}
		if _, err := pool.Exec(ctx, `
INSERT INTO admin_audit_logs (
	command_id, actor, action, target_user_id, target_peer_type, target_peer_id,
	dry_run, reason, request, result, status, error, created_at
) VALUES ($1, $2, $3, 0, '', 0, false, 'test', '{}', '{}', $4, '', now())`,
			commandID, actor, row.action, row.status); err != nil {
			t.Fatalf("seed audit row: %v", err)
		}
	}

	count := func(actorQuery, actionQuery, status string) int {
		t.Helper()
		got, err := store.auditLogsGlobal(ctx, actorQuery, actionQuery, status, 200)
		if err != nil {
			t.Fatalf("auditLogsGlobal(%q, %q, %q): %v", actorQuery, actionQuery, status, err)
		}
		n := 0
		for _, row := range got {
			if row.Actor == actor {
				n++
			}
		}
		return n
	}

	cases := []struct {
		name          string
		actor, action string
		status        string
		want          int
	}{
		{name: "actor part, other case", actor: "partial_operator_" + suffix[:3], want: 3},
		{name: "action part", actor: actor, action: "GIFT.", want: 2},
		{name: "action part and status", actor: actor, action: "gift", status: "failed", want: 1},
		{name: "underscore is literal", actor: actor, action: "gift_update", want: 0},
		{name: "percent is literal", actor: actor, action: "gift%", want: 0},
		{name: "status stays exact", actor: actor, status: "complete", want: 0},
	}
	for _, tc := range cases {
		if got := count(tc.actor, tc.action, tc.status); got != tc.want {
			t.Errorf("%s: got %d rows, want %d", tc.name, got, tc.want)
		}
	}
}
