package rpc

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap/zaptest"

	"github.com/owpengram/owpengram-td/clock"
	"telesrv/internal/domain"
)

type ttlAuthService struct {
	captureAuthService
	inactive []domain.Authorization
	touched  [][8]byte
	reset    []int64
}

func (s *ttlAuthService) ListInactiveAuthorizations(context.Context, time.Time, int) ([]domain.Authorization, error) {
	return s.inactive, nil
}

func (s *ttlAuthService) TouchAuthorization(_ context.Context, authKeyID [8]byte) error {
	s.touched = append(s.touched, authKeyID)
	return nil
}

func (s *ttlAuthService) ResetAuthorization(_ context.Context, userID, hash int64) (domain.Authorization, bool, error) {
	s.reset = append(s.reset, hash)
	for _, a := range s.inactive {
		if a.UserID == userID && a.Hash == hash {
			return a, true, nil
		}
	}
	return domain.Authorization{}, false, nil
}

type ttlLiveSessions struct {
	deletionCaptureSessions
	live map[[8]byte]bool
}

func (s *ttlLiveSessions) HasSessionsForBusinessAuthKey(id [8]byte) bool {
	return s.live[id]
}

// A session past its TTL is terminated like account.resetAuthorization; one
// that is connected right now is only marked active.
func TestAuthorizationTTLSweepTerminatesOnlyDisconnectedSessions(t *testing.T) {
	stale := [8]byte{1}
	connected := [8]byte{2}
	auth := &ttlAuthService{inactive: []domain.Authorization{
		{AuthKeyID: stale, UserID: 10, Hash: 111},
		{AuthKeyID: connected, UserID: 10, Hash: 222},
	}}
	sessions := &ttlLiveSessions{live: map[[8]byte]bool{connected: true}}
	r := New(Config{}, Deps{Auth: auth, Sessions: sessions}, zaptest.NewLogger(t), clock.System)

	if got := r.runAuthorizationTTLSweepOnce(context.Background(), 100); got != 1 {
		t.Fatalf("terminated = %d, want 1", got)
	}
	if len(auth.reset) != 1 || auth.reset[0] != 111 {
		t.Fatalf("reset hashes = %v, want [111]", auth.reset)
	}
	if len(auth.touched) != 1 || auth.touched[0] != connected {
		t.Fatalf("touched = %v, want only the connected key", auth.touched)
	}
	if !sessions.wasClosed(stale) || sessions.wasClosed(connected) {
		t.Fatalf("closed = %v, want only the stale key", sessions.closed)
	}
}
