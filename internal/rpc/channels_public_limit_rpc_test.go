package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// TestChannelsPublicLinkLimitRPC: at the public-link limit,
// channels.checkUsername (for a channel being created) answers
// CHANNELS_ADMIN_PUBLIC_TOO_MUCH, channels.getAdminedPublicChannels with
// check_limit answers the same error, and without it lists exactly the
// public channels the user owns (not ones they only administer) so the
// client can offer revoking one.
func TestChannelsPublicLinkLimitRPC(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 88101, Phone: "15550088101", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	other, err := userStore.Create(ctx, domain.User{AccessHash: 88102, Phone: "15550088102", FirstName: "Other"})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	usersSvc := appusers.NewService(userStore)
	channelsSvc := appchannels.NewService(memory.NewChannelStore(), appchannels.WithPublicChannelsLimit(1, 2, usersSvc))
	r := New(Config{}, Deps{
		Users:    usersSvc,
		Channels: channelsSvc,
		Sessions: &captureSessions{onlineUserIDs: []int64{owner.ID}},
	}, zaptest.NewLogger(t), clock.System)
	ownerCtx := WithUserID(ctx, owner.ID)

	// A foreign public channel the owner only administers.
	foreign, err := channelsSvc.CreateChannel(ctx, other.ID, domain.CreateChannelRequest{CreatorUserID: other.ID, Title: "foreign", Broadcast: true, MemberUserIDs: []int64{owner.ID}, Date: 1})
	if err != nil {
		t.Fatalf("create foreign: %v", err)
	}
	if _, err := channelsSvc.UpdateUsername(ctx, other.ID, domain.UpdateChannelUsernameRequest{ChannelID: foreign.Channel.ID, Username: "foreignlink"}); err != nil {
		t.Fatalf("foreign public: %v", err)
	}
	if _, err := channelsSvc.EditAdmin(ctx, other.ID, domain.EditChannelAdminRequest{ChannelID: foreign.Channel.ID, MemberID: owner.ID, AdminRights: domain.ChannelAdminRights{ChangeInfo: true}}); err != nil {
		t.Fatalf("promote owner in foreign: %v", err)
	}

	// Under the limit: check_limit returns the (empty) owned list.
	if _, err := r.onChannelsGetAdminedPublicChannels(ownerCtx, &tg.ChannelsGetAdminedPublicChannelsRequest{CheckLimit: true}); err != nil {
		t.Fatalf("check_limit under the limit: %v", err)
	}
	if ok, err := r.onChannelsCheckUsername(ownerCtx, &tg.ChannelsCheckUsernameRequest{Channel: &tg.InputChannelEmpty{}, Username: "ownlinkone"}); err != nil || !ok {
		t.Fatalf("checkUsername under the limit = %v, %v", ok, err)
	}

	own, err := channelsSvc.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "own", Broadcast: true, Date: 2})
	if err != nil {
		t.Fatalf("create own: %v", err)
	}
	if _, err := channelsSvc.UpdateUsername(ctx, owner.ID, domain.UpdateChannelUsernameRequest{ChannelID: own.Channel.ID, Username: "ownlinkone"}); err != nil {
		t.Fatalf("own public: %v", err)
	}

	if _, err := r.onChannelsCheckUsername(ownerCtx, &tg.ChannelsCheckUsernameRequest{Channel: &tg.InputChannelEmpty{}, Username: "ownlinktwo"}); !tgerr.Is(err, "CHANNELS_ADMIN_PUBLIC_TOO_MUCH") {
		t.Fatalf("checkUsername at the limit err = %v, want CHANNELS_ADMIN_PUBLIC_TOO_MUCH", err)
	}
	if _, err := r.onChannelsGetAdminedPublicChannels(ownerCtx, &tg.ChannelsGetAdminedPublicChannelsRequest{CheckLimit: true}); !tgerr.Is(err, "CHANNELS_ADMIN_PUBLIC_TOO_MUCH") {
		t.Fatalf("check_limit at the limit err = %v, want CHANNELS_ADMIN_PUBLIC_TOO_MUCH", err)
	}
	res, err := r.onChannelsGetAdminedPublicChannels(ownerCtx, &tg.ChannelsGetAdminedPublicChannelsRequest{})
	if err != nil {
		t.Fatalf("getAdminedPublicChannels: %v", err)
	}
	chats, ok := res.(*tg.MessagesChats)
	if !ok || len(chats.Chats) != 1 {
		t.Fatalf("getAdminedPublicChannels = %T %+v, want exactly the owned channel", res, res)
	}
	if ch, ok := chats.Chats[0].(*tg.Channel); !ok || ch.ID != own.Channel.ID {
		t.Fatalf("listed chat = %#v, want owned channel %d", chats.Chats[0], own.Channel.ID)
	}
	if _, err := r.onChannelsGetAdminedPublicChannels(ownerCtx, &tg.ChannelsGetAdminedPublicChannelsRequest{ByLocation: true, CheckLimit: true}); err != nil {
		t.Fatalf("by_location: %v", err)
	}
}
