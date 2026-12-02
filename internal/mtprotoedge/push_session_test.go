package mtprotoedge

import (
	"context"
	"testing"
	"time"

	"go.uber.org/zap/zaptest"

	"github.com/owpengram/owpengram-td/proto"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
)

// Tests for the MTProto internal push channel (account.registerDevice
// token_type=7). Android keeps one such ping-only connection per account; when
// an account is backgrounded or not selected, it is the only connection left,
// and incoming calls and messages must reach the phone through it.

func newPushTestConn(t *testing.T, authKey byte, sessionID int64, userID int64, ready bool) *Conn {
	t.Helper()
	c := &Conn{
		sessionID:       sessionID,
		authKeyID:       [8]byte{authKey},
		outbound:        make(chan *outboundOp, 8),
		outboundControl: make(chan *outboundOp, 8),
		outboundStop:    make(chan struct{}),
	}
	if userID != 0 {
		c.userID.Store(userID)
		c.userIDResolved.Store(true)
	}
	c.receivesUpdates.Store(ready)
	if err := c.FreezeLayerProfile(tlprofile.ProfileCanonical); err != nil {
		t.Fatal(err)
	}
	return c
}

func pushTestUpdate() *tg.Updates {
	return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdatePhoneCall{PhoneCall: &tg.PhoneCallEmpty{ID: 42}}}, Date: 1_900_000_000}
}

// The account is paused on the phone: only its push channel is connected. A
// durable update (an incoming call) must be delivered through it.
func TestPushSessionReceivesWhenDeviceHasNoRegularSession(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(500)
	push := newPushTestConn(t, 1, 0x7fff_0000_0000_0001, 0, false)
	if err := sm.Register(push); err != nil {
		t.Fatal(err)
	}
	sm.MarkPushSession(push.authKeyID, push.sessionID, userID)

	sent, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second)
	if err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v, want 1 delivery through the push channel", sent, err)
	}
	if len(push.outbound) != 1 {
		t.Fatalf("push channel outbound=%d, want 1", len(push.outbound))
	}
	if sm.IsUserOnline(userID) {
		t.Fatal("a push channel alone must not make the user online")
	}
}

// The same phone still has the account's main session: it gets the update and
// the push channel must stay quiet. A second copy of an incoming call makes the
// Android client auto-decline its own call as busy.
func TestPushSessionSkippedWhileDeviceHasRegularSession(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(501)
	main := newPushTestConn(t, 2, 10, userID, true)
	push := newPushTestConn(t, 2, 11, 0, false)
	for _, c := range []*Conn{main, push} {
		if err := sm.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	sm.MarkPushSession(push.authKeyID, push.sessionID, userID)

	sent, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second)
	if err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	if len(main.outbound) != 1 || len(push.outbound) != 0 {
		t.Fatalf("main=%d push=%d, want main=1 push=0", len(main.outbound), len(push.outbound))
	}

	// A main session that is not updates-ready yet queues the update; the push
	// channel must not get a copy either (the queue is flushed to the main one).
	main.receivesUpdates.Store(false)
	if _, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); err != nil {
		t.Fatal(err)
	}
	if len(push.outbound) != 0 {
		t.Fatalf("push channel got %d while the device had a not-ready main session", len(push.outbound))
	}
}

// Another phone of the same user (other auth key) is online; the paused phone
// still gets the update through its push channel.
func TestPushSessionDeliveredAlongsideOtherDevices(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(502)
	desktop := newPushTestConn(t, 3, 20, userID, true)
	phonePush := newPushTestConn(t, 4, 21, 0, false)
	for _, c := range []*Conn{desktop, phonePush} {
		if err := sm.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	sm.MarkPushSession(phonePush.authKeyID, phonePush.sessionID, userID)

	sent, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second)
	if err != nil || sent != 2 || len(desktop.outbound) != 1 || len(phonePush.outbound) != 1 {
		t.Fatalf("sent=%d err=%v desktop=%d phonePush=%d", sent, err, len(desktop.outbound), len(phonePush.outbound))
	}
}

// Typing/presence must not wake a paused account.
func TestPushSessionSkipsTransientUpdates(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(503)
	push := newPushTestConn(t, 5, 30, 0, false)
	if err := sm.Register(push); err != nil {
		t.Fatal(err)
	}
	sm.MarkPushSession(push.authKeyID, push.sessionID, userID)

	if _, err := sm.PushToUserTransientExceptAuthKeySession(context.Background(), userID, [8]byte{}, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); err != nil {
		t.Fatal(err)
	}
	if len(push.outbound) != 0 {
		t.Fatalf("transient update reached the push channel (%d)", len(push.outbound))
	}
}

// registerDevice is sent once; the push channel reconnects later with the same
// session id and must be indexed again. Registration before the channel
// connects must work too.
func TestPushSessionIndexedOnReconnect(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(504)
	first := newPushTestConn(t, 6, -5, 0, false) // negative: an unsigned id above MaxInt64
	sm.MarkPushSession(first.authKeyID, first.sessionID, userID)
	if err := sm.Register(first); err != nil {
		t.Fatal(err)
	}
	if sent, _ := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); sent != 1 {
		t.Fatalf("registered-before-connect channel: sent=%d, want 1", sent)
	}

	sm.Unregister(first)
	if sent, _ := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); sent != 0 {
		t.Fatalf("disconnected channel: sent=%d, want 0", sent)
	}
	if first.pushUserID.Load() != 0 {
		t.Fatal("pushUserID not cleared on disconnect")
	}

	second := newPushTestConn(t, 6, -5, 0, false)
	if err := sm.Register(second); err != nil {
		t.Fatal(err)
	}
	if sent, _ := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); sent != 1 || len(second.outbound) != 1 {
		t.Fatalf("reconnected channel: sent=%d outbound=%d, want 1", sent, len(second.outbound))
	}
}

// Logging out (or another account logging in on the same auth key) must cut
// the old owner's push channel: no cross-account leak.
func TestPushSessionDroppedWhenAuthKeyChangesUser(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const oldUser, newUser = int64(505), int64(506)
	main := newPushTestConn(t, 7, 40, oldUser, true)
	push := newPushTestConn(t, 7, 41, 0, false)
	for _, c := range []*Conn{main, push} {
		if err := sm.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	sm.MarkPushSession(push.authKeyID, push.sessionID, oldUser)

	// The main session logs into another account on the same auth key, then
	// disconnects (the phone pauses it).
	sm.BindUserForAuthKey(main.authKeyID, main.sessionID, newUser)
	sm.Unregister(main)

	if sent, _ := sm.PushToUserExceptSessionBestEffort(context.Background(), oldUser, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); sent != 0 || len(push.outbound) != 0 {
		t.Fatalf("old owner's update reached the device: sent=%d outbound=%d", sent, len(push.outbound))
	}
	sm.mu.RLock()
	registered := sm.isPushSessionLocked(connSessionKey(push))
	sm.mu.RUnlock()
	if registered {
		t.Fatal("foreign push registration was not dropped")
	}
}

func TestUnmarkPushSessionStopsDelivery(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(507)
	push := newPushTestConn(t, 8, 50, 0, false)
	if err := sm.Register(push); err != nil {
		t.Fatal(err)
	}
	sm.MarkPushSession(push.authKeyID, push.sessionID, userID)
	sm.UnmarkPushSession(push.authKeyID, push.sessionID)
	if sent, _ := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); sent != 0 {
		t.Fatalf("sent=%d after unregisterDevice, want 0", sent)
	}
}

func pushTestIncomingCall() *tg.Updates {
	return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdatePhoneCall{PhoneCall: &tg.PhoneCallRequested{ID: 43, Protocol: tg.PhoneCallProtocol{}}}}, Date: 1_900_000_000}
}

func drainTypeIDs(t *testing.T, c *Conn) []uint32 {
	t.Helper()
	var ids []uint32
	for len(c.outbound) > 0 {
		op := <-c.outbound
		if op.encoded == nil {
			t.Fatal("outbound op without encoded body")
		}
		ids = append(ids, op.encoded.typeID)
	}
	return ids
}

// An incoming call rings only after the client's phone.receivedCall succeeds,
// and a paused account queues that request until its network wakes. The push
// channel must get updatesTooLong (tgnet's native wake signal) right before
// the call.
func TestPushSessionWakesPausedAccountForIncomingCall(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(508)
	push := newPushTestConn(t, 9, 60, 0, false)
	if err := sm.Register(push); err != nil {
		t.Fatal(err)
	}
	sm.MarkPushSession(push.authKeyID, push.sessionID, userID)

	sent, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestIncomingCall(), time.Second)
	if err != nil || sent != 1 {
		t.Fatalf("sent=%d err=%v", sent, err)
	}
	ids := drainTypeIDs(t, push)
	if len(ids) != 2 || ids[0] != tg.UpdatesTooLongTypeID || ids[1] != tg.UpdatesTypeID {
		t.Fatalf("push channel got %#x, want [updatesTooLong, updates]", ids)
	}

	// Other call states and messages are shown straight from the push channel:
	// no wake, so no battery cost and no online flash.
	if _, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestUpdate(), time.Second); err != nil {
		t.Fatal(err)
	}
	if ids := drainTypeIDs(t, push); len(ids) != 1 || ids[0] != tg.UpdatesTypeID {
		t.Fatalf("non-call update: push channel got %#x, want [updates]", ids)
	}
}

// A device whose main session is connected is awake already: no wake signal.
func TestRegularSessionGetsIncomingCallWithoutWake(t *testing.T) {
	sm := NewSessionManager(zaptest.NewLogger(t))
	const userID = int64(509)
	main := newPushTestConn(t, 10, 70, userID, true)
	if err := sm.Register(main); err != nil {
		t.Fatal(err)
	}
	if _, err := sm.PushToUserExceptSessionBestEffort(context.Background(), userID, 0, proto.MessageFromServer, pushTestIncomingCall(), time.Second); err != nil {
		t.Fatal(err)
	}
	if ids := drainTypeIDs(t, main); len(ids) != 1 || ids[0] != tg.UpdatesTypeID {
		t.Fatalf("main session got %#x, want [updates]", ids)
	}
}
