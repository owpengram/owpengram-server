package postgres

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// TestDeletedChannelLookupCarriesTombstonePostgres: a deleted channel row is
// reported as ChannelDeletedError (still ErrChannelInvalid for internal
// callers) carrying the row, so RPC can answer CHANNEL_PRIVATE and
// channelForbidden like Telegram. An id that never existed stays plain
// ErrChannelInvalid. Gated on TELESRV_TEST_POSTGRES_DSN.
func TestDeletedChannelLookupCarriesTombstonePostgres(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	suffix := randomSuffix(t)

	users := NewUserStore(pool)
	owner, err := users.Create(ctx, domain.User{AccessHash: 93, Phone: "+1779" + suffix + "41", FirstName: "DelLookupOwner"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	stranger, err := users.Create(ctx, domain.User{AccessHash: 94, Phone: "+1779" + suffix + "42", FirstName: "DelLookupStranger"})
	if err != nil {
		t.Fatalf("create stranger: %v", err)
	}
	var channelID int64
	t.Cleanup(func() {
		if channelID != 0 {
			_, _ = pool.Exec(ctx, "DELETE FROM channels WHERE id = $1", channelID)
		}
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = ANY($1::bigint[])", []int64{owner.ID, stranger.ID})
	})

	channels := NewChannelStore(pool)
	created, err := channels.CreateChannel(ctx, domain.CreateChannelRequest{
		CreatorUserID: owner.ID, Title: "Del Lookup " + suffix, Megagroup: true, Date: 1700002000,
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	channelID = created.Channel.ID
	if _, err := channels.DeleteChannel(ctx, domain.DeleteChannelRequest{UserID: owner.ID, ChannelID: channelID, Date: 1700002100}); err != nil {
		t.Fatalf("delete channel: %v", err)
	}

	assertDeleted := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, domain.ErrChannelDeleted) || !errors.Is(err, domain.ErrChannelInvalid) {
			t.Fatalf("%s err = %v, want ChannelDeletedError matching ErrChannelInvalid", name, err)
		}
		ch, ok := domain.DeletedChannelFromError(err)
		if !ok || ch.ID != channelID || ch.AccessHash != created.Channel.AccessHash || ch.Title != created.Channel.Title || !ch.Megagroup || !ch.Deleted {
			t.Fatalf("%s tombstone = %+v ok=%v, want deleted row %d", name, ch, ok, channelID)
		}
	}
	_, err = channels.GetChannelByID(ctx, channelID)
	assertDeleted("GetChannelByID", err)
	_, err = channels.ResolveChannel(ctx, owner.ID, channelID)
	assertDeleted("ResolveChannel(former member)", err)
	_, err = channels.GetChannel(ctx, owner.ID, channelID)
	assertDeleted("GetChannel(former member)", err)
	_, err = channels.GetChannel(ctx, stranger.ID, channelID)
	assertDeleted("GetChannel(stranger)", err)

	_, err = channels.GetChannelByID(ctx, channelID+1_000_000_000)
	if !errors.Is(err, domain.ErrChannelInvalid) || errors.Is(err, domain.ErrChannelDeleted) {
		t.Fatalf("unknown id err = %v, want plain ErrChannelInvalid", err)
	}
}
