package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// The read-model caches are invalidated asynchronously through LISTEN/NOTIFY.
// These tests run without a listener, which freezes the caches exactly as they
// are in the window between a commit and the NOTIFY delivery, and check that
// channels.readHistory never takes its answer from that stale state.

func newReadCacheTestChannel(t *testing.T, channels *ChannelStore, phonePrefix string) (ctx context.Context, owner, reader domain.User, channelID int64) {
	t.Helper()
	pool := testPool(t)
	ctx = context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	var err error
	owner, err = users.Create(ctx, domain.User{AccessHash: 4101, Phone: phonePrefix + suffix + "01", FirstName: "ReadCacheOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	reader, err = users.Create(ctx, domain.User{AccessHash: 4102, Phone: phonePrefix + suffix + "02", FirstName: "ReadCacheReader"})
	if err != nil {
		t.Fatalf("create reader: %v", err)
	}
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, reader.ID})
	})
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID,
		Title:         "Read Cache " + suffix,
		Megagroup:     true,
		MemberUserIDs: []int64{reader.ID},
		Date:          1700002000,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID = created.Channel.ID
	return ctx, owner, reader, channelID
}

func TestChannelReadHistoryStillUnreadIgnoresStaleDialogCache(t *testing.T) {
	pool := testPool(t)
	dialogCache := NewChannelDialogCache(1000)
	memberCache := NewChannelMemberCache(1000)
	channels := NewChannelStore(pool,
		WithChannelRowCache(NewChannelRowCache(1000)),
		WithChannelMemberCache(memberCache),
		WithChannelDialogCache(dialogCache))
	ctx, owner, reader, channelID := newReadCacheTestChannel(t, channels, "+1779")

	sent, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: owner.ID, ChannelID: channelID, RandomID: 941001, Message: "unread before read", Date: 1700002010,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	channel, err := channels.channelByID(ctx, pool, channelID)
	if err != nil {
		t.Fatalf("load channel: %v", err)
	}
	// Warm the reader's dialog projection the way getDialogs/getPeerDialogs do.
	warm, err := channels.getChannelDialog(ctx, pool, reader.ID, channel)
	if err != nil {
		t.Fatalf("warm dialog: %v", err)
	}
	// The creation service message counts as unread too, like any incoming one.
	if warm.UnreadCount < 1 {
		t.Fatalf("warm unread = %d, want >= 1", warm.UnreadCount)
	}
	if _, ok := dialogCache.get(reader.ID, channelID); !ok {
		t.Fatalf("dialog projection should be cached after warm-up")
	}

	read, err := channels.ReadChannelHistory(ctx, domain.ReadChannelHistoryRequest{
		UserID: reader.ID, ChannelID: channelID, MaxID: sent.Message.ID, Date: 1700002020,
	})
	if err != nil {
		t.Fatalf("read history: %v", err)
	}
	if !read.Changed || read.MaxID != sent.Message.ID {
		t.Fatalf("read = changed %v max %d, want changed true max %d", read.Changed, read.MaxID, sent.Message.ID)
	}
	// This value is sent to the user's other devices in updateReadChannelInbox.
	if read.StillUnreadCount != 0 {
		t.Fatalf("still_unread_count = %d, want 0 (taken from the pre-read cached dialog)", read.StillUnreadCount)
	}
	if read.Dialog.ReadInboxMaxID != sent.Message.ID {
		t.Fatalf("result dialog read_inbox_max_id = %d, want %d", read.Dialog.ReadInboxMaxID, sent.Message.ID)
	}
	if cached, ok := dialogCache.get(reader.ID, channelID); ok && cached.UnreadCount != 0 {
		t.Fatalf("stale cached dialog survived the read: unread %d", cached.UnreadCount)
	}
	after, err := channels.getChannelDialog(ctx, pool, reader.ID, channel)
	if err != nil {
		t.Fatalf("reload dialog: %v", err)
	}
	if after.UnreadCount != 0 || after.ReadInboxMaxID != sent.Message.ID {
		t.Fatalf("dialog after read = unread %d read_inbox %d, want 0 / %d", after.UnreadCount, after.ReadInboxMaxID, sent.Message.ID)
	}
}

func TestChannelReadHistoryCoversMessageNewerThanCachedTop(t *testing.T) {
	pool := testPool(t)
	rowCache := NewChannelRowCache(1000)
	channels := NewChannelStore(pool,
		WithChannelRowCache(rowCache),
		WithChannelMemberCache(NewChannelMemberCache(1000)),
		WithChannelDialogCache(NewChannelDialogCache(1000)))
	ctx, owner, reader, channelID := newReadCacheTestChannel(t, channels, "+1780")

	first, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: owner.ID, ChannelID: channelID, RandomID: 942001, Message: "first", Date: 1700002110,
	})
	if err != nil {
		t.Fatalf("send first: %v", err)
	}
	if _, err := channels.ReadChannelHistory(ctx, domain.ReadChannelHistoryRequest{
		UserID: reader.ID, ChannelID: channelID, MaxID: first.Message.ID, Date: 1700002111,
	}); err != nil {
		t.Fatalf("read first: %v", err)
	}
	// Cache the channel row with top = first. The send below does not
	// invalidate it synchronously; only the NOTIFY listener would.
	if _, err := channels.channelByID(ctx, pool, channelID); err != nil {
		t.Fatalf("warm channel row: %v", err)
	}
	if cached, ok := rowCache.get(channelID); !ok || cached.TopMessageID != first.Message.ID {
		t.Fatalf("row cache top = %d (cached %v), want %d", cached.TopMessageID, ok, first.Message.ID)
	}
	second, err := channels.SendChannelMessage(ctx, domain.SendChannelMessageRequest{
		UserID: owner.ID, ChannelID: channelID, RandomID: 942002, Message: "second, e.g. a service message", Date: 1700002120,
	})
	if err != nil {
		t.Fatalf("send second: %v", err)
	}
	if cached, ok := rowCache.get(channelID); ok && cached.TopMessageID >= second.Message.ID {
		t.Skip("row cache was refreshed synchronously by the send; the stale-top window cannot be reproduced")
	}

	read, err := channels.ReadChannelHistory(ctx, domain.ReadChannelHistoryRequest{
		UserID: reader.ID, ChannelID: channelID, MaxID: second.Message.ID, Date: 1700002121,
	})
	if err != nil {
		t.Fatalf("read second: %v", err)
	}
	if !read.Changed || read.MaxID != second.Message.ID {
		t.Fatalf("read = changed %v max %d, want changed true max %d (clamped to the cached top)", read.Changed, read.MaxID, second.Message.ID)
	}
	if read.StillUnreadCount != 0 {
		t.Fatalf("still_unread_count = %d, want 0", read.StillUnreadCount)
	}
	var readInbox int
	if err := pool.QueryRow(ctx, `SELECT read_inbox_max_id FROM channel_members WHERE channel_id = $1 AND user_id = $2`,
		channelID, reader.ID).Scan(&readInbox); err != nil {
		t.Fatalf("load read_inbox_max_id: %v", err)
	}
	if readInbox != second.Message.ID {
		t.Fatalf("stored read_inbox_max_id = %d, want %d", readInbox, second.Message.ID)
	}
}
