package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
)

type recordingUserProjectionFactInvalidator struct {
	freezes []int64
}

func (r *recordingUserProjectionFactInvalidator) InvalidateAccountFreezeFact(userID int64) {
	r.freezes = append(r.freezes, userID)
}

func TestAdminUserFactHooksInvalidateBeforeProjectionRefresh(t *testing.T) {
	facts := &recordingUserProjectionFactInvalidator{}
	router := New(Config{}, Deps{UserProjectionFacts: facts}, zaptest.NewLogger(t), clock.System)
	if err := router.NotifyAccountFreezeChanged(context.Background(), domain.AccountFreeze{UserID: 77, Frozen: true}); err != nil {
		t.Fatalf("NotifyAccountFreezeChanged: %v", err)
	}
	if err := router.NotifyUserChanged(context.Background(), domain.User{ID: 88}); err != nil {
		t.Fatalf("NotifyUserChanged: %v", err)
	}
	if len(facts.freezes) != 1 || facts.freezes[0] != 77 {
		t.Fatalf("freeze invalidations = %v, want [77]", facts.freezes)
	}
	// The only durable fact this server caches is the account freeze; there
	// is no collectible-phone registry (fragment.getCollectibleInfo answers
	// COLLECTIBLE_NOT_FOUND for every phone), so a user change has nothing
	// else here to invalidate. The upstream merge carried a test for a
	// collectible-phone fact cache whose production half never came along.
	if len(facts.freezes) != 1 {
		t.Fatalf("user change must not touch freeze facts: %v", facts.freezes)
	}
}
