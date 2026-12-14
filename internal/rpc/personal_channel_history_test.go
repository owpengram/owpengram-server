package rpc

import (
	"context"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appchannels "telesrv/internal/app/channels"
	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/memory"
	"telesrv/internal/store/postgres"
)

type personalChannelFixture struct {
	r        *Router
	owner    domain.User
	viewer   domain.User
	channel  domain.Channel
	visible  []int
	topID    int
	usernick string
}

func TestPersonalChannelHistoryForNonMemberMemory(t *testing.T) {
	runPersonalChannelHistoryScenarios(t, func(t *testing.T) (store.UserStore, store.ChannelStore) {
		return memory.NewUserStore(), memory.NewChannelStore()
	}, nil)
}

func TestPersonalChannelHistoryForNonMemberPostgres(t *testing.T) {
	dsn := os.Getenv("TELESRV_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TELESRV_TEST_POSTGRES_DSN to run the personal channel history check on PostgreSQL")
	}
	if err := postgres.Migrate(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := postgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	runPersonalChannelHistoryScenarios(t, func(t *testing.T) (store.UserStore, store.ChannelStore) {
		return postgres.NewUserStore(pool), postgres.NewChannelStore(pool)
	}, func(t *testing.T, channelID, userID int64, minID int) {
		// A row left before the leave path dropped the boundary (production data).
		if _, err := pool.Exec(context.Background(), `
UPDATE channel_members
SET available_min_id = $3, history_clear_anchor_id = $3, history_clear_anchor_date = 100
WHERE channel_id = $1 AND user_id = $2 AND status = 'left'`, channelID, userID, minID); err != nil {
			t.Fatal(err)
		}
	})
}

func runPersonalChannelHistoryScenarios(t *testing.T, stores func(t *testing.T) (store.UserStore, store.ChannelStore), legacyBoundary func(t *testing.T, channelID, userID int64, minID int)) {
	if legacyBoundary != nil {
		t.Run("left row with a legacy cleared-history boundary", func(t *testing.T) {
			f := newPersonalChannelFixture(t, stores)
			ctx := WithUserID(context.Background(), f.viewer.ID)
			input := &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
			if _, err := f.r.onChannelsJoinChannel(ctx, input); err != nil {
				t.Fatalf("join: %v", err)
			}
			if _, err := f.r.onChannelsLeaveChannel(ctx, input); err != nil {
				t.Fatalf("leave: %v", err)
			}
			legacyBoundary(t, f.channel.ID, f.viewer.ID, f.topID-1)
			assertPersonalChannelReadable(t, f)
		})
	}
	t.Run("fresh viewer", func(t *testing.T) {
		f := newPersonalChannelFixture(t, stores)
		assertPersonalChannelReadable(t, f)
	})
	t.Run("viewer joined and left", func(t *testing.T) {
		f := newPersonalChannelFixture(t, stores)
		ctx := WithUserID(context.Background(), f.viewer.ID)
		input := &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
		if _, err := f.r.onChannelsJoinChannel(ctx, input); err != nil {
			t.Fatalf("join: %v", err)
		}
		if _, err := f.r.onChannelsLeaveChannel(ctx, input); err != nil {
			t.Fatalf("leave: %v", err)
		}
		assertPersonalChannelReadable(t, f)
	})
	t.Run("viewer cleared history then left", func(t *testing.T) {
		f := newPersonalChannelFixture(t, stores)
		ctx := WithUserID(context.Background(), f.viewer.ID)
		input := &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
		if _, err := f.r.onChannelsJoinChannel(ctx, input); err != nil {
			t.Fatalf("join: %v", err)
		}
		if _, err := f.r.onChannelsDeleteHistory(ctx, &tg.ChannelsDeleteHistoryRequest{Channel: input, MaxID: f.topID - 1}); err != nil {
			t.Fatalf("delete history: %v", err)
		}
		if _, err := f.r.onChannelsLeaveChannel(ctx, input); err != nil {
			t.Fatalf("leave: %v", err)
		}
		assertPersonalChannelReadable(t, f)

		// Joining from the preview must not collapse the history again.
		if _, err := f.r.onChannelsJoinChannel(ctx, input); err != nil {
			t.Fatalf("rejoin: %v", err)
		}
		peer := &tg.InputPeerChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}
		res, err := personalChannelDispatch(t, f.r, f.viewer.ID, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: 50})
		if err != nil {
			t.Fatalf("getHistory after rejoin: %v", err)
		}
		if got := personalChannelMessageIDs(t, res); fmt.Sprint(got) != fmt.Sprint(f.visible) {
			t.Fatalf("getHistory after rejoin ids = %v, want %v", got, f.visible)
		}
	})
}

func newPersonalChannelFixture(t *testing.T, stores func(t *testing.T) (store.UserStore, store.ChannelStore)) personalChannelFixture {
	t.Helper()
	ctx := context.Background()
	users, channels := stores(t)
	suffix := time.Now().UnixNano() % 1_000_000_000
	owner, err := users.Create(ctx, domain.User{AccessHash: 9101, Phone: fmt.Sprintf("1591%09d", suffix), FirstName: "Owner"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := users.Create(ctx, domain.User{AccessHash: 9102, Phone: fmt.Sprintf("1592%09d", suffix), FirstName: "Viewer"})
	if err != nil {
		t.Fatal(err)
	}
	channelService := appchannels.NewService(channels)
	r := New(Config{}, Deps{Users: appusers.NewService(users), Channels: channelService}, zaptest.NewLogger(t), clock.System)
	created, err := channelService.CreateChannel(ctx, owner.ID, domain.CreateChannelRequest{CreatorUserID: owner.ID, Title: "Personal", Broadcast: true, Date: 100})
	if err != nil {
		t.Fatal(err)
	}
	nick := fmt.Sprintf("pchan%d", suffix)
	ch, err := channelService.UpdateUsername(ctx, owner.ID, domain.UpdateChannelUsernameRequest{UserID: owner.ID, ChannelID: created.Channel.ID, Username: nick})
	if err != nil {
		t.Fatal(err)
	}
	ownerCtx := WithUserID(ctx, owner.ID)
	peer := &tg.InputPeerChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
	for i := 0; i < 12; i++ {
		if _, err := r.onMessagesSendMessage(ownerCtx, &tg.MessagesSendMessageRequest{Peer: peer, Message: fmt.Sprintf("post %d", i), RandomID: suffix*100 + int64(i)}); err != nil {
			t.Fatalf("post %d: %v", i, err)
		}
	}
	history, err := channelService.GetHistory(ctx, owner.ID, domain.ChannelHistoryFilter{ChannelID: ch.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int
	for _, msg := range history.Messages {
		ids = append(ids, msg.ID)
	}
	sort.Ints(ids)
	if len(ids) < 12 {
		t.Fatalf("owner history ids = %v", ids)
	}
	// Delete a few posts in the middle, like the reported channel (ids 3,6,7,10,11).
	toDelete := []int{ids[len(ids)-12+1], ids[len(ids)-12+4], ids[len(ids)-12+5], ids[len(ids)-12+8], ids[len(ids)-12+9]}
	if _, err := r.onChannelsDeleteMessages(ownerCtx, &tg.ChannelsDeleteMessagesRequest{Channel: &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, ID: toDelete}); err != nil {
		t.Fatalf("delete posts: %v", err)
	}
	deleted := map[int]bool{}
	for _, id := range toDelete {
		deleted[id] = true
	}
	var visible []int
	for _, id := range ids {
		if !deleted[id] {
			visible = append(visible, id)
		}
	}
	if ok, err := r.onAccountUpdatePersonalChannel(ownerCtx, &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}); err != nil || !ok {
		t.Fatalf("update personal channel: %v %v", ok, err)
	}
	return personalChannelFixture{r: r, owner: owner, viewer: viewer, channel: ch, visible: visible, topID: ids[len(ids)-1], usernick: nick}
}

func personalChannelDispatch(t *testing.T, r *Router, userID int64, req bin.Encoder) (bin.Encoder, error) {
	t.Helper()
	var in bin.Buffer
	if err := req.Encode(&in); err != nil {
		t.Fatalf("encode %T: %v", req, err)
	}
	return r.Dispatch(WithUserID(context.Background(), userID), [8]byte{}, 0, &in)
}

func personalChannelMessageIDs(t *testing.T, res bin.Encoder) []int {
	t.Helper()
	var list []tg.MessageClass
	switch v := res.(type) {
	case *tg.MessagesChannelMessages:
		list = v.Messages
	case *tg.MessagesMessages:
		list = v.Messages
	case *tg.MessagesMessagesSlice:
		list = v.Messages
	default:
		t.Fatalf("history result = %T", res)
	}
	var ids []int
	for _, m := range list {
		if _, empty := m.(*tg.MessageEmpty); empty {
			continue
		}
		ids = append(ids, m.GetID())
	}
	sort.Ints(ids)
	return ids
}

func assertPersonalChannelReadable(t *testing.T, f personalChannelFixture) {
	t.Helper()
	full, err := f.r.onUsersGetFullUser(WithUserID(context.Background(), f.viewer.ID), &tg.InputUser{UserID: f.owner.ID, AccessHash: f.owner.AccessHash})
	if err != nil {
		t.Fatalf("getFullUser: %v", err)
	}
	pcID, ok := full.FullUser.GetPersonalChannelID()
	if !ok || pcID != f.channel.ID {
		t.Fatalf("personal_channel_id = %d,%v want %d", pcID, ok, f.channel.ID)
	}
	if msgID, _ := full.FullUser.GetPersonalChannelMessage(); msgID != f.topID {
		t.Fatalf("personal_channel_message = %d want %d", msgID, f.topID)
	}
	if len(full.Chats) != 1 {
		t.Fatalf("getFullUser chats = %#v", full.Chats)
	}
	chat, ok := full.Chats[0].(*tg.Channel)
	if !ok {
		t.Fatalf("personal channel chat = %T", full.Chats[0])
	}
	if chat.Min || !chat.Left {
		t.Fatalf("personal channel chat min=%v left=%v, want full non-member object", chat.Min, chat.Left)
	}
	hash, _ := chat.GetAccessHash()
	peer := &tg.InputPeerChannel{ChannelID: chat.ID, AccessHash: hash}
	input := &tg.InputChannel{ChannelID: chat.ID, AccessHash: hash}

	// tdesktop: showPeerHistory(channel, personal_channel_message) -> getHistory around the post.
	res, err := personalChannelDispatch(t, f.r, f.viewer.ID, &tg.MessagesGetHistoryRequest{Peer: peer, OffsetID: f.topID, AddOffset: -25, Limit: 50})
	if err != nil {
		t.Fatalf("getHistory around: %v", err)
	}
	if got := personalChannelMessageIDs(t, res); fmt.Sprint(got) != fmt.Sprint(f.visible) {
		t.Fatalf("getHistory around ids = %v, want %v", got, f.visible)
	}
	// Plain first page (Android / opening without a target message).
	res, err = personalChannelDispatch(t, f.r, f.viewer.ID, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: 50})
	if err != nil {
		t.Fatalf("getHistory: %v", err)
	}
	if got := personalChannelMessageIDs(t, res); fmt.Sprint(got) != fmt.Sprint(f.visible) {
		t.Fatalf("getHistory ids = %v, want %v", got, f.visible)
	}
	// Older page below the shown post.
	res, err = personalChannelDispatch(t, f.r, f.viewer.ID, &tg.MessagesGetHistoryRequest{Peer: peer, OffsetID: f.topID, Limit: 50})
	if err != nil {
		t.Fatalf("getHistory older: %v", err)
	}
	if got := personalChannelMessageIDs(t, res); fmt.Sprint(got) != fmt.Sprint(f.visible[:len(f.visible)-1]) {
		t.Fatalf("getHistory older ids = %v, want %v", got, f.visible[:len(f.visible)-1])
	}

	fullChannel, err := f.r.onChannelsGetFullChannel(WithUserID(context.Background(), f.viewer.ID), input)
	if err != nil {
		t.Fatalf("getFullChannel: %v", err)
	}
	cf, ok := fullChannel.FullChat.(*tg.ChannelFull)
	if !ok {
		t.Fatalf("full chat = %T", fullChannel.FullChat)
	}
	if minID, ok := cf.GetAvailableMinID(); ok && minID >= f.visible[0] {
		t.Fatalf("channelFull.available_min_id = %d hides history %v", minID, f.visible)
	}

	diff, err := personalChannelDispatch(t, f.r, f.viewer.ID, &tg.UpdatesGetChannelDifferenceRequest{Channel: input, Filter: &tg.ChannelMessagesFilterEmpty{}, Pts: cf.Pts, Limit: 100})
	if err != nil {
		t.Fatalf("getChannelDifference: %v", err)
	}
	switch d := diff.(type) {
	case *tg.UpdatesChannelDifferenceEmpty, *tg.UpdatesChannelDifference:
	case *tg.UpdatesChannelDifferenceTooLong:
		t.Fatalf("getChannelDifference at current pts = TooLong %#v", d)
	default:
		t.Fatalf("getChannelDifference = %T", diff)
	}

	search, err := personalChannelDispatch(t, f.r, f.viewer.ID, &tg.MessagesSearchRequest{Peer: peer, Filter: &tg.InputMessagesFilterEmpty{}, Limit: 50})
	if err != nil {
		t.Fatalf("messages.search: %v", err)
	}
	_ = search

	dialogs, err := personalChannelDispatch(t, f.r, f.viewer.ID, &tg.MessagesGetPeerDialogsRequest{Peers: []tg.InputDialogPeerClass{&tg.InputDialogPeer{Peer: peer}}})
	if err != nil {
		t.Fatalf("getPeerDialogs: %v", err)
	}
	t.Logf("getPeerDialogs = %#v", dialogs)
}
