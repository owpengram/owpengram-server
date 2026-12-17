package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// Forward headers on posts forwarded into a broadcast channel: a note the user
// wrote in Saved Messages goes without one (as in Telegram, whose clients then
// send no drop_author), someone else's message keeps it unless drop_author.
func TestMessagesForwardMessagesHeaderToBroadcastChannel(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	owner, err := users.Create(ctx, domain.User{AccessHash: 61, Phone: "15550004021", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	friend, err := users.Create(ctx, domain.User{AccessHash: 62, Phone: "15550004022", FirstName: "Friend"})
	if err != nil {
		t.Fatalf("create friend: %v", err)
	}
	channels := appchannels.NewService(memory.NewChannelStore())
	created, err := channels.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{
		CreatorUserID: owner.ID,
		Title:         "News",
		Broadcast:     true,
		Date:          1700001300,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	self := domain.Peer{Type: domain.PeerTypeUser, ID: owner.ID}
	other := domain.Peer{Type: domain.PeerTypeUser, ID: friend.ID}
	to := &tg.InputPeerChannel{ChannelID: created.Channel.ID, AccessHash: created.Channel.AccessHash}

	for _, tc := range []struct {
		name       string
		source     domain.Message
		fromPeer   tg.InputPeerClass
		dropAuthor bool
		randomID   int64
		wantHeader bool
	}{
		{"own Saved Messages note", domain.Message{ID: 9, OwnerUserID: owner.ID, Peer: self, From: self, Date: 1700001290, Body: "note"},
			&tg.InputPeerSelf{}, false, 9001, false},
		{"someone else's message", domain.Message{ID: 10, OwnerUserID: owner.ID, Peer: other, From: other, Date: 1700001291, Body: "hi"},
			&tg.InputPeerUser{UserID: friend.ID, AccessHash: friend.AccessHash}, false, 9002, true},
		{"someone else's message, drop_author", domain.Message{ID: 10, OwnerUserID: owner.ID, Peer: other, From: other, Date: 1700001291, Body: "hi"},
			&tg.InputPeerUser{UserID: friend.ID, AccessHash: friend.AccessHash}, true, 9003, false},
	} {
		messages := &captureMessages{getMessagesListed: true, list: domain.MessageList{Messages: []domain.Message{tc.source}}}
		r := New(Config{}, Deps{
			Users:    appusers.NewService(users),
			Messages: messages,
			Channels: channels,
			Sessions: &captureSessions{},
		}, zaptest.NewLogger(t), clock.System)
		reqCtx := WithSessionID(WithRawAuthKeyID(WithUserID(ctx, owner.ID), [8]byte{2}), 72)
		req := &tg.MessagesForwardMessagesRequest{FromPeer: tc.fromPeer, ToPeer: to, ID: []int{tc.source.ID}, RandomID: []int64{tc.randomID}, DropAuthor: tc.dropAuthor}
		res, err := r.onMessagesForwardMessages(reqCtx, req)
		if err != nil {
			t.Fatalf("%s: forward: %v", tc.name, err)
		}
		var got *tg.Message
		if updates, ok := res.(*tg.Updates); ok {
			for _, u := range updates.Updates {
				if nm, ok := u.(*tg.UpdateNewChannelMessage); ok {
					got, _ = nm.Message.(*tg.Message)
				}
			}
		}
		if got == nil {
			t.Fatalf("%s: no channel message in %T", tc.name, res)
		}
		if _, hasHeader := got.GetFwdFrom(); hasHeader != tc.wantHeader {
			t.Fatalf("%s: fwd_from present = %v, want %v", tc.name, hasHeader, tc.wantHeader)
		}
	}
}
