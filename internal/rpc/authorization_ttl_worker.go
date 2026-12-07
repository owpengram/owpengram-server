package rpc

import (
	"context"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// authorizationTTLService is the auth service side of the inactive-session
// sweep: list sessions past their owner's authorization TTL, mark live ones
// active, and revoke the rest exactly like account.resetAuthorization.
type authorizationTTLService interface {
	ListInactiveAuthorizations(ctx context.Context, now time.Time, limit int) ([]domain.Authorization, error)
	TouchAuthorization(ctx context.Context, authKeyID [8]byte) error
	ResetAuthorization(ctx context.Context, userID, hash int64) (domain.Authorization, bool, error)
}

// businessAuthKeyLiveness tells whether a session is connected right now.
type businessAuthKeyLiveness interface {
	HasSessionsForBusinessAuthKey(authKeyID [8]byte) bool
}

// RunAuthorizationTTLSweeper terminates sessions that have been inactive for
// longer than their owner's authorization TTL (account.setAuthorizationTTL,
// "Automatically terminate old sessions" in the clients).
func (r *Router) RunAuthorizationTTLSweeper(ctx context.Context, interval time.Duration, batch int) {
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	if batch <= 0 {
		batch = 500
	}
	r.runAuthorizationTTLSweepOnce(ctx, batch)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.runAuthorizationTTLSweepOnce(ctx, batch)
		}
	}
}

// runAuthorizationTTLSweepOnce returns how many sessions it terminated.
func (r *Router) runAuthorizationTTLSweepOnce(ctx context.Context, batch int) int {
	svc, ok := r.deps.Auth.(authorizationTTLService)
	if !ok {
		return 0
	}
	sweepCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	candidates, err := svc.ListInactiveAuthorizations(sweepCtx, r.clock.Now().UTC(), batch)
	if err != nil {
		r.log.Warn("list inactive authorizations", zap.Error(err))
		return 0
	}
	liveness, _ := r.deps.Sessions.(businessAuthKeyLiveness)
	terminated := 0
	for _, candidate := range candidates {
		if liveness != nil && liveness.HasSessionsForBusinessAuthKey(candidate.AuthKeyID) {
			// Connected right now, so it is active; record that instead of
			// logging out a device in use.
			if err := svc.TouchAuthorization(sweepCtx, candidate.AuthKeyID); err != nil {
				r.log.Warn("touch live authorization", zap.Error(err))
			}
			continue
		}
		deleted, found, err := svc.ResetAuthorization(sweepCtx, candidate.UserID, candidate.Hash)
		if err != nil {
			r.log.Warn("terminate inactive authorization", zap.Int64("user_id", candidate.UserID), zap.Error(err))
			continue
		}
		if !found {
			continue
		}
		// Same runtime half as onAccountResetAuthorization.
		r.revokeAuthKeySessions(deleted.AuthKeyID)
		_ = r.clearAuthKeyState(context.Background(), deleted.AuthKeyID)
		r.discardSecretChatsForAuthKey(context.Background(), businessAuthKeyInt64(deleted.AuthKeyID), candidate.UserID)
		terminated++
		r.log.Info("inactive session terminated",
			zap.Int64("user_id", candidate.UserID),
			zap.String("device_model", candidate.DeviceModel),
			zap.String("platform", candidate.Platform),
			zap.Time("active_at", candidate.ActiveAt))
	}
	return terminated
}
