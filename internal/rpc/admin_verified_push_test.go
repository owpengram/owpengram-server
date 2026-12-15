package rpc

import (
	"context"
	"sync"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/proto"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// recordingUserPushSessions keeps every PushToUser* message per recipient;
// captureSessions only keeps the last one.
type recordingUserPushSessions struct {
	*captureSessions
	mu     sync.Mutex
	byUser map[int64][]tg.UpdatesClass
}

func (s *recordingUserPushSessions) PushToUserExceptAuthKeySession(ctx context.Context, userID int64, excludeAuthKeyID [8]byte, excludeSessionID int64, t proto.MessageType, msg tg.UpdatesClass) (int, error) {
	s.mu.Lock()
	if s.byUser == nil {
		s.byUser = make(map[int64][]tg.UpdatesClass)
	}
	s.byUser[userID] = append(s.byUser[userID], msg)
	s.mu.Unlock()
	return s.captureSessions.PushToUserExceptAuthKeySession(ctx, userID, excludeAuthKeyID, excludeSessionID, t, msg)
}

func (s *recordingUserPushSessions) pushesFor(userID int64) []tg.UpdatesClass {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tg.UpdatesClass(nil), s.byUser[userID]...)
}

// The admin panel's set-verified lands in the main process as
// NotifyUserModerationFlagsChanged. The owner's own sessions must get the fresh
// self user (self flag set, so clients refresh their account list), and online
// accounts that have the peer in contacts/dialogs must get it as an ordinary
// peer. Presence comes from the live tracker, so an online target is not
// downgraded to "last seen recently" by the badge push.
func TestAdminVerifiedChangePushesFreshUserToOwnerAndAudience(t *testing.T) {
	const (
		targetID        = int64(2002)
		onlineViewerID  = int64(1001)
		offlineViewerID = int64(3003)
	)
	users := &verifiedNotifyUsers{
		user:     domain.User{ID: targetID, AccessHash: 77, FirstName: "Alice", Verified: true},
		found:    true,
		audience: []int64{targetID, onlineViewerID, offlineViewerID},
	}
	sessions := &recordingUserPushSessions{captureSessions: &captureSessions{
		onlineUserIDs: []int64{targetID, onlineViewerID},
	}}
	r := New(Config{}, Deps{Users: users, Sessions: sessions}, zap.NewNop(), clock.System)
	seedUserFullProjection(t, r, onlineViewerID, targetID)

	if err := r.NotifyUserModerationFlagsChanged(context.Background(), domain.User{
		ID: targetID, FirstName: "Alice", Verified: true,
	}); err != nil {
		t.Fatalf("notify verified change: %v", err)
	}

	if _, ok := r.userFullProjectionCache.Lookup(onlineViewerID, targetID); ok {
		t.Fatal("viewer userFull projection survived the verified change")
	}
	if got := sessions.pushesFor(offlineViewerID); len(got) != 0 {
		t.Fatalf("offline viewer got %d pushes, want none", len(got))
	}

	for _, tc := range []struct {
		recipient int64
		self      bool
	}{
		{recipient: targetID, self: true},
		{recipient: onlineViewerID, self: false},
	} {
		pushes := sessions.pushesFor(tc.recipient)
		if len(pushes) != 1 {
			t.Fatalf("recipient %d got %d pushes, want 1", tc.recipient, len(pushes))
		}
		updates, ok := pushes[0].(*tg.Updates)
		if !ok || len(updates.Updates) != 1 {
			t.Fatalf("recipient %d push = %T %+v", tc.recipient, pushes[0], pushes[0])
		}
		if refresh, ok := updates.Updates[0].(*tg.UpdateUser); !ok || refresh.UserID != targetID {
			t.Fatalf("recipient %d update = %T %+v, want updateUser(%d)", tc.recipient, updates.Updates[0], updates.Updates[0], targetID)
		}
		if updates.Seq != 0 {
			t.Fatalf("recipient %d seq = %d, want non-sequenced updates", tc.recipient, updates.Seq)
		}
		if len(updates.Users) != 1 {
			t.Fatalf("recipient %d users = %+v", tc.recipient, updates.Users)
		}
		user, ok := updates.Users[0].(*tg.User)
		if !ok || user.ID != targetID || !user.Verified || user.Min {
			t.Fatalf("recipient %d user = %T %+v", tc.recipient, updates.Users[0], updates.Users[0])
		}
		if user.Self != tc.self {
			t.Fatalf("recipient %d user.self = %v, want %v", tc.recipient, user.Self, tc.self)
		}
		if _, online := user.Status.(*tg.UserStatusOnline); !online {
			t.Fatalf("recipient %d status = %T, want the live online status", tc.recipient, user.Status)
		}
	}
}
