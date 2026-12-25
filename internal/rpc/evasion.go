package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Ban evasion gates (docs/ban-evasion.md). Restricted accounts may not create
// channels, groups or bots (400 USER_RESTRICTED) nor add people to groups and
// channels (400 PEER_FLOOD); every account may add at most
// TELESRV_MEMBER_ADD_LIMIT_PER_DAY people a day who do not have it as a
// contact (400 PEER_FLOOD). Private messages to non-contacts are checked in
// the messages service.

// signupRateLimitWaitSeconds is the FLOOD_WAIT a sign-up over the per-IP or
// per-subnet daily limit gets.
const signupRateLimitWaitSeconds = 3600

// EvasionGate is the slice of internal/app/evasion.Service the RPC layer uses.
type EvasionGate interface {
	CheckCreate(ctx context.Context, userID int64) error
	CheckMemberAdd(ctx context.Context, actorUserID int64, invitees []int64) (int, error)
	RecordMemberAdd(ctx context.Context, actorUserID, channelID int64, n int)
}

func peerFloodErr() error { return tgerr.New(400, "PEER_FLOOD") }

func userRestrictedErr() error { return tgerr.New(400, "USER_RESTRICTED") }

// checkEvasionCreate refuses channel/group creation by a restricted account.
func (r *Router) checkEvasionCreate(ctx context.Context, userID int64) error {
	if r == nil || r.deps.Evasion == nil {
		return nil
	}
	if err := r.deps.Evasion.CheckCreate(ctx, userID); errors.Is(err, domain.ErrAccountRestricted) {
		return userRestrictedErr()
	}
	return nil
}

// checkEvasionMemberAdd runs before userID adds invitees to a group or
// channel. It returns the count to pass to recordEvasionMemberAdd once the
// add succeeded. The gate's own failures never block the add.
func (r *Router) checkEvasionMemberAdd(ctx context.Context, userID int64, invitees []int64) (int, error) {
	if r == nil || r.deps.Evasion == nil || len(invitees) == 0 {
		return 0, nil
	}
	n, err := r.deps.Evasion.CheckMemberAdd(ctx, userID, invitees)
	switch {
	case err == nil:
		return n, nil
	case errors.Is(err, domain.ErrPeerFlood):
		return 0, peerFloodErr()
	default:
		if r.log != nil {
			r.log.Warn("evasion member-add check failed", zap.Int64("user_id", userID), zap.Error(err))
		}
		return 0, nil
	}
}

func (r *Router) recordEvasionMemberAdd(ctx context.Context, userID, channelID int64, n int) {
	if r == nil || r.deps.Evasion == nil || n <= 0 {
		return
	}
	r.deps.Evasion.RecordMemberAdd(ctx, userID, channelID, n)
}
