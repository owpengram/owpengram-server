package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

type miscStickerFiles struct {
	FilesService
	sets []domain.StickerSet
}

func (f *miscStickerFiles) ResolveStickerSet(_ context.Context, ref domain.StickerSetRef) (domain.StickerSet, []domain.Document, bool, error) {
	for _, set := range f.sets {
		if (ref.Kind == domain.StickerSetRefByID && ref.ID == set.ID) || (ref.Kind == domain.StickerSetRefByShortName && ref.ShortName == set.ShortName) {
			return set, nil, true, nil
		}
	}
	return domain.StickerSet{}, nil, false, nil
}

// wave4-misc: a supergroup's sticker set is stored by channels.setStickers,
// shown in channelFull and reachable from the Bot API.
func TestGroupStickerSet(t *testing.T) {
	f := newBotAPIReceiveFixture(t, true)
	f.router.deps.Files = &miscStickerFiles{sets: []domain.StickerSet{
		{ID: 501, AccessHash: 7, ShortName: "cats", Title: "Cats", Kind: domain.StickerSetKindStickers},
		{ID: 502, AccessHash: 8, ShortName: "emoji", Title: "Emoji", Kind: domain.StickerSetKindEmoji, Emojis: true},
	}}
	f.router.deps.ChannelStickerSets = memory.NewChannelStickerSetStore()
	chatID := f.chatID()

	_, err := f.router.BotAPISetChatStickerSet(f.ctx, f.bot.ID, chatID, "cats")
	wantBotAPIText(t, "not admin", err, "CHAT_ADMIN_REQUIRED")
	f.promoteBot(t, domain.ChannelAdminRights{ChangeInfo: true})
	_, err = f.router.BotAPISetChatStickerSet(f.ctx, f.bot.ID, chatID, "nothing")
	wantBotAPIText(t, "unknown set", err, "STICKERSET_INVALID")
	_, err = f.router.BotAPISetChatStickerSet(f.ctx, f.bot.ID, chatID, "emoji")
	wantBotAPIText(t, "emoji set", err, "STICKERSET_INVALID")
	if ok, err := f.router.BotAPISetChatStickerSet(f.ctx, f.bot.ID, chatID, "cats"); err != nil || !ok {
		t.Fatalf("set = %v %v", ok, err)
	}
	info, err := f.router.BotAPIGetChat(f.ctx, f.bot.ID, chatID)
	if err != nil || info.StickerSetName != "cats" || !info.CanSetStickerSet {
		t.Fatalf("getChat = %q %v %v", info.StickerSetName, info.CanSetStickerSet, err)
	}

	// The owner's client sees it in channelFull, with can_set_stickers.
	ownerCtx := WithUserID(f.ctx, f.owner.ID)
	full := func(ctx context.Context) *tg.ChannelFull {
		t.Helper()
		out, err := f.router.onChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash})
		if err != nil {
			t.Fatal(err)
		}
		return out.FullChat.(*tg.ChannelFull)
	}
	for i := 0; i < 2; i++ { // the second read comes from the projection cache
		got := full(ownerCtx)
		set, ok := got.GetStickerset()
		if !ok || set.ShortName != "cats" || !got.CanSetStickers {
			t.Fatalf("channelFull[%d] = %+v %v", i, set, got.CanSetStickers)
		}
	}
	member := f.addMember(t, "15550004321")
	if got := full(WithUserID(f.ctx, member.ID)); got.CanSetStickers {
		t.Fatal("member may set stickers")
	} else if _, ok := got.GetStickerset(); !ok {
		t.Fatal("member does not see the set")
	}

	if ok, err := f.router.BotAPISetChatStickerSet(f.ctx, f.bot.ID, chatID, ""); err != nil || !ok {
		t.Fatalf("delete = %v %v", ok, err)
	}
	if _, ok := full(ownerCtx).GetStickerset(); ok {
		t.Fatal("set kept after delete")
	}
	// A member cannot set it over MTProto.
	if _, err := f.router.onChannelsSetStickers(WithUserID(f.ctx, member.ID), &tg.ChannelsSetStickersRequest{
		Channel: &tg.InputChannel{ChannelID: f.channel.ID, AccessHash: f.channel.AccessHash}, Stickerset: &tg.InputStickerSetShortName{ShortName: "cats"},
	}); err == nil {
		t.Fatal("member set the sticker set")
	}
}
