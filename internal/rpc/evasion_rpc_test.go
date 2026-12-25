package rpc

import (
	"context"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type fakeEvasionGate struct {
	restricted map[int64]bool
	limit      int
	added      map[int64]int
}

func (g *fakeEvasionGate) CheckCreate(_ context.Context, userID int64) error {
	if g.restricted[userID] {
		return domain.ErrAccountRestricted
	}
	return nil
}

func (g *fakeEvasionGate) CheckMemberAdd(_ context.Context, actor int64, invitees []int64) (int, error) {
	if g.restricted[actor] || g.added[actor]+len(invitees) > g.limit {
		return 0, domain.ErrPeerFlood
	}
	return len(invitees), nil
}

func (g *fakeEvasionGate) RecordMemberAdd(_ context.Context, actor, _ int64, n int) {
	g.added[actor] += n
}

func TestEvasionGatesOnChannelCreateAndInvite(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, _ := userStore.Create(ctx, domain.User{AccessHash: 71, Phone: "15550007101", FirstName: "Owner"})
	restricted, _ := userStore.Create(ctx, domain.User{AccessHash: 72, Phone: "15550007102", FirstName: "Evader"})
	a, _ := userStore.Create(ctx, domain.User{AccessHash: 73, Phone: "15550007103", FirstName: "A"})
	b, _ := userStore.Create(ctx, domain.User{AccessHash: 74, Phone: "15550007104", FirstName: "B"})
	gate := &fakeEvasionGate{restricted: map[int64]bool{restricted.ID: true}, limit: 1, added: map[int64]int{}}
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: appchannels.NewService(memory.NewChannelStore()),
		Sessions: &captureSessions{},
		Evasion:  gate,
	}, zaptest.NewLogger(t), clock.System)

	if _, err := r.onChannelsCreateChannel(WithUserID(ctx, restricted.ID), &tg.ChannelsCreateChannelRequest{Title: "Nope", Megagroup: true}); err == nil || !strings.Contains(err.Error(), "USER_RESTRICTED") {
		t.Fatalf("restricted createChannel err = %v, want USER_RESTRICTED", err)
	}
	if _, err := r.onMessagesCreateChat(WithUserID(ctx, restricted.ID), &tg.MessagesCreateChatRequest{Title: "Nope"}); err == nil || !strings.Contains(err.Error(), "USER_RESTRICTED") {
		t.Fatalf("restricted createChat err = %v, want USER_RESTRICTED", err)
	}

	created, err := r.onChannelsCreateChannel(WithUserID(ctx, owner.ID), &tg.ChannelsCreateChannelRequest{Title: "Group", Megagroup: true})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channel := created.(*tg.Updates).Chats[0].(*tg.Channel)
	in := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	if _, err := r.onChannelsInviteToChannel(WithUserID(ctx, owner.ID), &tg.ChannelsInviteToChannelRequest{
		Channel: in, Users: []tg.InputUserClass{&tg.InputUser{UserID: a.ID, AccessHash: a.AccessHash}},
	}); err != nil {
		t.Fatalf("first invite: %v", err)
	}
	if gate.added[owner.ID] != 1 {
		t.Fatalf("member add not recorded: %v", gate.added)
	}
	if _, err := r.onChannelsInviteToChannel(WithUserID(ctx, owner.ID), &tg.ChannelsInviteToChannelRequest{
		Channel: in, Users: []tg.InputUserClass{&tg.InputUser{UserID: b.ID, AccessHash: b.AccessHash}},
	}); err == nil || !strings.Contains(err.Error(), "PEER_FLOOD") {
		t.Fatalf("invite over the limit err = %v, want PEER_FLOOD", err)
	}
}
