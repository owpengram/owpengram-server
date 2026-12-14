package rpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appdialogs "telesrv/internal/app/dialogs"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// TestDeletedChannelAnswersLikeTelegramRPC: a channel deleted without the
// channels.deleteChannel fan-out (moderation SQL, members offline) must not
// answer CHANNEL_INVALID to its former members -- Android retries that
// forever. Telegram answers CHANNEL_PRIVATE and returns channelForbidden; the
// server additionally re-sends the updateChannel tombstone (rate-limited) so
// Android drops the dialog.
func TestDeletedChannelAnswersLikeTelegramRPC(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	owner, err := userStore.Create(ctx, domain.User{AccessHash: 41, Phone: "15550001041", FirstName: "Owner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	member, err := userStore.Create(ctx, domain.User{AccessHash: 42, Phone: "15550001042", FirstName: "Member"})
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	channelStore := memory.NewChannelStore()
	sessions := &captureSessions{}
	r := New(Config{}, Deps{
		Users:    appusers.NewService(userStore),
		Channels: appchannels.NewService(channelStore),
		Dialogs:  appdialogs.NewService(memory.NewDialogStore(), channelStore),
		Sessions: sessions,
	}, zaptest.NewLogger(t), clock.System)

	created, err := r.onMessagesCreateChat(WithUserID(ctx, owner.ID), &tg.MessagesCreateChatRequest{
		Users: []tg.InputUserClass{&tg.InputUser{UserID: member.ID, AccessHash: member.AccessHash}},
		Title: "Squatted",
	})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}
	channel := created.Updates.(*tg.Updates).Chats[0].(*tg.Channel)
	// Store-level delete: no RPC fan-out, like the moderation cleanup.
	if _, err := channelStore.DeleteChannel(ctx, domain.DeleteChannelRequest{UserID: owner.ID, ChannelID: channel.ID, Date: 1700000000}); err != nil {
		t.Fatalf("store delete channel: %v", err)
	}
	sessions.clearMessages()

	memberCtx := WithUserID(ctx, member.ID)
	inputChannel := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	inputPeer := &tg.InputPeerChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash}
	dispatch := func(req bin.Encoder) (bin.Encoder, error) {
		t.Helper()
		var b bin.Buffer
		if err := req.Encode(&b); err != nil {
			t.Fatalf("encode %T: %v", req, err)
		}
		return r.Dispatch(memberCtx, [8]byte{}, 0, &b)
	}
	wantPrivate := func(name string, err error) {
		t.Helper()
		if !tgerr.Is(err, "CHANNEL_PRIVATE") {
			t.Fatalf("%s err = %v, want CHANNEL_PRIVATE", name, err)
		}
	}

	_, err = r.onUpdatesGetChannelDifference(memberCtx, &tg.UpdatesGetChannelDifferenceRequest{
		Channel: inputChannel, Filter: &tg.ChannelMessagesFilterEmpty{}, Pts: 1, Limit: 100,
	})
	wantPrivate("getChannelDifference", err)

	// The first failing call pushes the tombstone to the member.
	pushed, ok := sessions.lastUserPush().(*tg.Updates)
	if !ok || len(pushed.Updates) != 1 || len(pushed.Chats) != 1 {
		t.Fatalf("tombstone push = %T %+v, want updateChannel + channelForbidden", sessions.lastUserPush(), sessions.lastUserPush())
	}
	if update, ok := pushed.Updates[0].(*tg.UpdateChannel); !ok || update.ChannelID != channel.ID {
		t.Fatalf("tombstone update = %#v, want updateChannel %d", pushed.Updates[0], channel.ID)
	}
	forbidden, ok := pushed.Chats[0].(*tg.ChannelForbidden)
	if !ok || forbidden.ID != channel.ID || forbidden.AccessHash != channel.AccessHash || forbidden.Title != channel.Title || !forbidden.Megagroup {
		t.Fatalf("tombstone chat = %#v, want channelForbidden of %d", pushed.Chats[0], channel.ID)
	}
	if got := sessions.pushedUserIDs(); len(got) != 1 || got[0] != member.ID {
		t.Fatalf("tombstone recipients = %v, want only %d", got, member.ID)
	}
	sessions.clearMessages()

	_, err = r.onChannelsGetFullChannel(memberCtx, inputChannel)
	wantPrivate("getFullChannel", err)
	_, err = dispatch(&tg.MessagesGetHistoryRequest{Peer: inputPeer, Limit: 20})
	wantPrivate("getHistory", err)
	_, err = dispatch(&tg.MessagesSearchRequest{Peer: inputPeer, Q: "x", Filter: &tg.InputMessagesFilterEmpty{}, Limit: 20})
	wantPrivate("search", err)
	_, err = r.onChannelsGetMessages(memberCtx, &tg.ChannelsGetMessagesRequest{
		Channel: inputChannel, ID: []tg.InputMessageClass{&tg.InputMessageID{ID: 1}},
	})
	wantPrivate("channels.getMessages", err)
	// Rate-limited: Android answers the tombstone with getFullChannel, which
	// must not push it again.
	if got := sessions.lastUserPush(); got != nil {
		t.Fatalf("repeat tombstone push = %#v, want none within the interval", got)
	}

	chats, err := r.onChannelsGetChannels(memberCtx, []tg.InputChannelClass{inputChannel})
	if err != nil {
		t.Fatalf("getChannels: %v", err)
	}
	list := chats.(*tg.MessagesChats).Chats
	if len(list) != 1 {
		t.Fatalf("getChannels chats = %#v, want one channelForbidden", list)
	}
	if got, ok := list[0].(*tg.ChannelForbidden); !ok || got.ID != channel.ID || got.AccessHash != channel.AccessHash {
		t.Fatalf("getChannels chat = %#v, want channelForbidden %d", list[0], channel.ID)
	}

	// A wrong access hash learns nothing: no tombstone, no chat.
	stranger, err := userStore.Create(ctx, domain.User{AccessHash: 43, Phone: "15550001043", FirstName: "Stranger"})
	if err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	strangerCtx := WithUserID(ctx, stranger.ID)
	badHash := &tg.InputChannel{ChannelID: channel.ID, AccessHash: channel.AccessHash + 1}
	_, err = r.onUpdatesGetChannelDifference(strangerCtx, &tg.UpdatesGetChannelDifferenceRequest{
		Channel: badHash, Filter: &tg.ChannelMessagesFilterEmpty{}, Pts: 1, Limit: 100,
	})
	wantPrivate("getChannelDifference(bad hash)", err)
	if got := sessions.pushedUserIDs(); len(got) != 0 {
		t.Fatalf("bad-hash tombstone recipients = %v, want none", got)
	}
	chats, err = r.onChannelsGetChannels(strangerCtx, []tg.InputChannelClass{badHash})
	if err != nil {
		t.Fatalf("getChannels(bad hash): %v", err)
	}
	if list := chats.(*tg.MessagesChats).Chats; len(list) != 0 {
		t.Fatalf("getChannels(bad hash) chats = %#v, want none", list)
	}

	// Ids that never existed keep CHANNEL_INVALID.
	_, err = r.onUpdatesGetChannelDifference(memberCtx, &tg.UpdatesGetChannelDifferenceRequest{
		Channel: &tg.InputChannel{ChannelID: channel.ID + 1000, AccessHash: 7}, Filter: &tg.ChannelMessagesFilterEmpty{}, Pts: 1, Limit: 100,
	})
	if !tgerr.Is(err, "CHANNEL_INVALID") {
		t.Fatalf("unknown channel err = %v, want CHANNEL_INVALID", err)
	}

	// Deleted channels are not listed in the former member's dialogs.
	dialogs, err := dispatch(&tg.MessagesGetDialogsRequest{OffsetPeer: &tg.InputPeerEmpty{}, Limit: 20})
	if err != nil {
		t.Fatalf("getDialogs: %v", err)
	}
	if got, ok := dialogs.(*tg.MessagesDialogs); !ok || len(got.Dialogs) != 0 || len(got.Chats) != 0 {
		t.Fatalf("member dialogs = %#v, want deleted channel hidden", dialogs)
	}
}

func TestChannelDeletedErrorMatchesInvalid(t *testing.T) {
	err := domain.NewChannelDeletedError(domain.Channel{ID: 5, AccessHash: 9, Title: "gone"})
	if !errors.Is(err, domain.ErrChannelDeleted) || !errors.Is(err, domain.ErrChannelInvalid) || errors.Is(err, domain.ErrChannelPrivate) {
		t.Fatalf("errors.Is mismatch for %v", err)
	}
	if ch, ok := domain.DeletedChannelFromError(err); !ok || ch.ID != 5 || ch.AccessHash != 9 || !ch.Deleted {
		t.Fatalf("DeletedChannelFromError = %+v %v", ch, ok)
	}
	if _, ok := domain.DeletedChannelFromError(domain.ErrChannelInvalid); ok {
		t.Fatal("plain ErrChannelInvalid must not carry a tombstone")
	}
	if !tgerr.Is(channelInvalidErr(err), "CHANNEL_PRIVATE") {
		t.Fatalf("channelInvalidErr(deleted) = %v, want CHANNEL_PRIVATE", channelInvalidErr(err))
	}
	if !tgerr.Is(channelInvalidErr(domain.ErrChannelInvalid), "CHANNEL_INVALID") {
		t.Fatal("plain invalid must stay CHANNEL_INVALID")
	}
}

func TestDeletedChannelTombstoneLimiter(t *testing.T) {
	var l deletedChannelTombstoneLimiter
	now := time.Unix(1_700_000_000, 0)
	if !l.allow(1, 2, now) {
		t.Fatal("first tombstone must be allowed")
	}
	if l.allow(1, 2, now.Add(time.Minute)) {
		t.Fatal("repeat within the interval must be suppressed")
	}
	if !l.allow(1, 3, now) || !l.allow(4, 2, now) {
		t.Fatal("other user/channel pairs are independent")
	}
	if !l.allow(1, 2, now.Add(deletedChannelTombstoneInterval)) {
		t.Fatal("tombstone must be allowed again after the interval")
	}
}
