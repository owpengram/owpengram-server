package main

import (
	"context"
	"fmt"
	"net/http"

	"telesrv/internal/domain"
)

// "Grant to everyone" credits every real account. Its confirmation asks the
// operator to type the total number of Stars it creates (accounts x amount),
// so the page needs the number of accounts before the dialog opens. This read
// counts exactly the rows CreditAll credits (internal/store/postgres/stars.go):
// not a bot, not deleted, not a system account.

const starsGrantAllReachQuery = `
SELECT count(*) FROM users
WHERE is_bot = false AND deleted_at IS NULL AND id <> ALL($1::bigint[])`

func (r *readStore) StarsGrantAllReach(ctx context.Context) (int64, error) {
	if r == nil || r.pool == nil {
		return 0, fmt.Errorf("read store is not configured")
	}
	var count int64
	if err := r.pool.QueryRow(ctx, starsGrantAllReachQuery, domain.SystemUserIDs()).Scan(&count); err != nil {
		return 0, fmt.Errorf("count grant-all reach: %w", err)
	}
	return count, nil
}

func (s *server) handleStarsGrantAllReachAPI(w http.ResponseWriter, r *http.Request) {
	if s.read == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "read store is not configured")
		return
	}
	count, err := s.read.StarsGrantAllReach(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"accounts": count})
}
