package postgres

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave4-misc: a supergroup keeps one sticker set; removing it or the channel
// removes the row.
func TestChannelStickerSetStore(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	users := NewUserStore(pool)
	owner := createTestUser(t, ctx, users, "+1778"+suffix+"01", "StickerOwner", "")
	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Stickers " + suffix, Megagroup: true, Date: 1700000000,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID := created.Channel.ID
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", owner.ID)
	})
	store := NewChannelStickerSetStore(pool)
	if got, err := store.ChannelStickerSet(ctx, channelID); err != nil || got != 0 {
		t.Fatalf("initial = %d %v", got, err)
	}
	for _, setID := range []int64{501, 502} {
		if err := store.SetChannelStickerSet(ctx, channelID, setID); err != nil {
			t.Fatal(err)
		}
		if got, err := store.ChannelStickerSet(ctx, channelID); err != nil || got != setID {
			t.Fatalf("after set %d = %d %v", setID, got, err)
		}
	}
	if err := store.SetChannelStickerSet(ctx, channelID, 0); err != nil {
		t.Fatal(err)
	}
	if got, err := store.ChannelStickerSet(ctx, channelID); err != nil || got != 0 {
		t.Fatalf("after delete = %d %v", got, err)
	}
	if err := store.SetChannelStickerSet(ctx, channelID, 503); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM channel_sticker_sets WHERE channel_id = $1", channelID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows after channel delete = %d %v", rows, err)
	}
	if err := store.SetChannelStickerSet(ctx, 0, 1); err == nil {
		t.Fatal("invalid channel accepted")
	}
}
