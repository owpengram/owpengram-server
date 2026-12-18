package rpc

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// wave2-profile: read-only sticker methods resolve seeded sets by name and
// never hand out a non-emoji document through getCustomEmojiStickers.
func TestBotAPIStickerReadMethods(t *testing.T) {
	ctx := context.Background()
	sticker := domain.Document{ID: 501, MimeType: "image/webp", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker, Alt: "x", W: 512, H: 512}}}
	emoji := domain.Document{ID: 601, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrCustomEmoji, Alt: "y"}}}
	private := domain.Document{ID: 701, MimeType: "application/pdf"}
	files := &fakeFiles{
		docs: map[int64]domain.Document{501: sticker, 601: emoji, 701: private},
		sets: map[domain.StickerSetKind][]domain.StickerSet{
			domain.StickerSetKindStickers: {{ID: 1, ShortName: "cats", Title: "Cats", DocumentIDs: []int64{501}}},
			domain.StickerSetKindSystem:   {{ID: 2, SystemKey: domain.StickerSetSystemKeyEmojiDefaultTopicIcons, DocumentIDs: []int64{601}}},
		},
	}
	r := &Router{deps: Deps{Files: files}}

	set, docs, err := r.BotAPIGetStickerSet(ctx, 9, "cats")
	if err != nil || set.Title != "Cats" || len(docs) != 1 || docs[0].ID != 501 {
		t.Fatalf("getStickerSet = %+v %+v %v", set, docs, err)
	}
	_, _, err = r.BotAPIGetStickerSet(ctx, 9, "dogs")
	wantBotAPIErr(t, "unknown set", err, "STICKERSET_INVALID")

	got, err := r.BotAPIGetCustomEmojiStickers(ctx, 9, []int64{701, 601, 501, 601, 999})
	if err != nil || len(got) != 1 || got[0].ID != 601 {
		t.Fatalf("getCustomEmojiStickers = %+v %v", got, err)
	}
	icons, err := r.BotAPIGetForumTopicIconStickers(ctx, 9)
	if err != nil || len(icons) != 1 || icons[0].ID != 601 {
		t.Fatalf("getForumTopicIconStickers = %+v %v", icons, err)
	}
	files.sets = nil
	if icons, err := r.BotAPIGetForumTopicIconStickers(ctx, 9); err != nil || len(icons) != 0 {
		t.Fatalf("unseeded icons = %+v %v", icons, err)
	}
}
