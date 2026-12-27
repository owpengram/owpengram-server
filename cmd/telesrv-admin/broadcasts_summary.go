package main

import (
	"context"
	"fmt"
	"time"

	"telesrv/internal/domain"
)

// BroadcastSummary is the header of the Broadcasts page: how many campaigns
// there are in total, when the last one was created, and how many accounts an
// "All users" broadcast would reach right now. The last number is what the
// operator types to confirm sending to everyone.
type BroadcastSummary struct {
	Total            int64      `json:"total"`
	LastCreatedAt    *time.Time `json:"last_created_at"`
	AllUsersAudience int64      `json:"all_users_audience"`
}

// BroadcastSummary counts with the same exclusion the broadcast store uses
// when it snapshots an "all" campaign (internal/store/postgres/broadcast.go
// eligibleBroadcastUsersSQL): real accounts only, no bots, no deleted
// accounts, no system users.
func (s *readStore) BroadcastSummary(ctx context.Context) (BroadcastSummary, error) {
	var out BroadcastSummary
	var last *time.Time
	if err := s.pool.QueryRow(ctx, `
SELECT
	(SELECT count(*) FROM broadcasts),
	(SELECT max(created_at) FROM broadcasts),
	(SELECT count(*) FROM users WHERE NOT is_bot AND deleted_at IS NULL AND id <> ALL($1::bigint[]))`,
		domain.SystemUserIDs()).Scan(&out.Total, &last, &out.AllUsersAudience); err != nil {
		return BroadcastSummary{}, fmt.Errorf("broadcast summary: %w", err)
	}
	if last != nil {
		t := last.UTC()
		out.LastCreatedAt = &t
	}
	return out, nil
}
