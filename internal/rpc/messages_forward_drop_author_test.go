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

// Forwarding one's own Saved Messages post into a broadcast channel with "hide sender name"
// (drop_author) must store the post without a forward header.
func TestMessagesForwardMessagesDropAuthorToBroadcastChannel(t *testing.T) {
	ctx := context.Background()
	users := memory.NewUserStore()
	owner, err := users.Create(ctx, domain.User{AccessHash: 61, Phone: "15550004021", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	channelStore := memory.NewChannelStore()
	channels := appchannels.NewService(channelStore)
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
	messages := &captureMessages{
		getMessagesListed: true,
		list: domain.MessageList{Messages: []domain.Message{
			{ID: 9, OwnerUserID: owner.ID, Peer: self, From: self, Date: 1700001290, Body: "announcement"},
		}},
	}
	r := New(Config{}, Deps{
		Users:    appusers.NewService(users),
		Messages: messages,
		Channels: channels,
		Sessions: &captureSessions{},
	}, zaptest.NewLogger(t), clock.System)
	reqCtx := WithSessionID(WithRawAuthKeyID(WithUserID(ctx, owner.ID), [8]byte{2}), 72)
	to := &tg.InputPeerChannel{ChannelID: created.Channel.ID, AccessHash: created.Channel.AccessHash}

	for _, tc := range []struct {
		name       string
		dropAuthor bool
		randomID   int64
		wantHeader bool
	}{
		{"plain forward keeps the header", false, 9001, true},
		{"drop_author removes it", true, 9002, false},
	} {
		req := &tg.MessagesForwardMessagesRequest{FromPeer: &tg.InputPeerSelf{}, ToPeer: to, ID: []int{9}, RandomID: []int64{tc.randomID}, DropAuthor: tc.dropAuthor}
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
		_, hasHeader := got.GetFwdFrom()
		if hasHeader != tc.wantHeader {
			t.Fatalf("%s: fwd_from present = %v, want %v", tc.name, hasHeader, tc.wantHeader)
		}
	}
}
