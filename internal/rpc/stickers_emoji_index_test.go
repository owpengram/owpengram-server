package rpc

import (
	"context"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
	"telesrv/internal/seed/catalog"
)

func emojiStickerRouter(t *testing.T) *Router {
	t.Helper()
	files := &fakeFiles{
		docs: map[int64]domain.Document{
			201: {ID: 201, AccessHash: 1, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker}}},
			202: {ID: 202, AccessHash: 2, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker}}},
			301: {ID: 301, AccessHash: 3, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker}}},
			401: {ID: 401, AccessHash: 4, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker}}},
			402: {ID: 402, AccessHash: 5, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker}}},
			403: {ID: 403, AccessHash: 6, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrSticker}}},
		},
		sets: map[domain.StickerSetKind][]domain.StickerSet{
			domain.StickerSetKindStickers: {
				{ID: 10, Hash: 1, Packs: []domain.StickerPack{
					{Emoticon: "👍", DocumentIDs: []int64{201, 202}},
					{Emoticon: "🔥", DocumentIDs: []int64{301}},
					{Emoticon: "👋", DocumentIDs: []int64{401}},
					{Emoticon: "⭐", DocumentIDs: []int64{402}},
					{Emoticon: "📂", DocumentIDs: []int64{403}},
				}},
				{ID: 12, Hash: 2, Archived: true, Packs: []domain.StickerPack{
					{Emoticon: "👍", DocumentIDs: []int64{999}}, // 归档集应被排除
				}},
			},
		},
	}
	return New(Config{}, Deps{Files: files}, zaptest.NewLogger(t), clock.System)
}

func stickerDocIDs(t *testing.T, res tg.MessagesStickersClass) []int64 {
	t.Helper()
	full, ok := res.(*tg.MessagesStickers)
	if !ok {
		t.Fatalf("res = %T, want *tg.MessagesStickers", res)
	}
	ids := make([]int64, 0, len(full.Stickers))
	for _, d := range full.Stickers {
		if doc, ok := d.(*tg.Document); ok {
			ids = append(ids, doc.ID)
		}
	}
	return ids
}

// TestMessagesGetStickersByEmoji 验证 emoji→贴纸索引检索 + 归档排除 + hash notModified
// + hash=0 永不返回 NotModified（崩溃安全契约）+ 变体选择符归一化。
func TestMessagesGetStickersByEmoji(t *testing.T) {
	r := emojiStickerRouter(t)
	ctx := WithUserID(context.Background(), 1000000001)

	first, err := r.onMessagesGetStickers(ctx, &tg.MessagesGetStickersRequest{Emoticon: "👍"})
	if err != nil {
		t.Fatalf("getStickers 👍: %v", err)
	}
	ids := stickerDocIDs(t, first)
	if len(ids) != 2 || ids[0] != 201 || ids[1] != 202 {
		t.Fatalf("👍 stickers = %v, want [201 202]（归档集 999 排除）", ids)
	}
	hash := first.(*tg.MessagesStickers).Hash
	if hash == 0 {
		t.Fatal("hash must be non-zero for cache round-trips")
	}

	// hash 命中 → NotModified。
	if again, err := r.onMessagesGetStickers(ctx, &tg.MessagesGetStickersRequest{Emoticon: "👍", Hash: hash}); err != nil {
		t.Fatalf("getStickers 👍 hash: %v", err)
	} else if _, ok := again.(*tg.MessagesStickersNotModified); !ok {
		t.Fatalf("re-get with hash = %T, want NotModified", again)
	}

	// 崩溃安全：hash=0 永远返回完整响应（DrKLO premium 预览强转，notModified 会闪退）。
	if zero, err := r.onMessagesGetStickers(ctx, &tg.MessagesGetStickersRequest{Emoticon: "👍", Hash: 0}); err != nil {
		t.Fatalf("getStickers 👍 hash=0: %v", err)
	} else if _, ok := zero.(*tg.MessagesStickers); !ok {
		t.Fatalf("hash=0 = %T, want full *tg.MessagesStickers (never NotModified)", zero)
	}

	// 另一个 emoji。
	if ids := stickerDocIDs(t, mustStickers(t, r, ctx, "🔥", 0)); len(ids) != 1 || ids[0] != 301 {
		t.Fatalf("🔥 stickers = %v, want [301]", ids)
	}

	// 变体选择符归一化：👍 + VS16 仍匹配。
	if ids := stickerDocIDs(t, mustStickers(t, r, ctx, "👍️", 0)); len(ids) != 2 {
		t.Fatalf("👍+VS16 stickers = %v, want 2 (variation selector 归一化)", ids)
	}

	// 未知 emoji → 空。
	if ids := stickerDocIDs(t, mustStickers(t, r, ctx, "🦄", 0)); len(ids) != 0 {
		t.Fatalf("unknown emoji stickers = %v, want empty", ids)
	}
}

// TestMessagesGetStickersSpecialCategories 固定 TDesktop、DrKLO Android 与
// Telegram-iOS 共用的特殊类别标记。这些标记不是普通复合 emoji：服务端应把它们
// 解析到对应的基础目录，同时不能拆分任意多 emoji 查询。
func TestMessagesGetStickersSpecialCategories(t *testing.T) {
	r := emojiStickerRouter(t)
	ctx := WithUserID(context.Background(), 1000000001)

	tests := []struct {
		name      string
		emoticon  string
		base      string
		wantDocID int64
	}{
		{name: "greeting", emoticon: "👋⭐️", base: "👋", wantDocID: 401},
		{name: "greeting_without_vs16", emoticon: "👋⭐", base: "👋", wantDocID: 401},
		{name: "premium_preview", emoticon: "⭐️⭐️", base: "⭐", wantDocID: 402},
		{name: "premium_preview_mixed_vs16", emoticon: "⭐⭐️", base: "⭐", wantDocID: 402},
		{name: "all_premium", emoticon: "📂⭐️", base: "📂", wantDocID: 403},
		{name: "all_premium_without_vs16", emoticon: "📂⭐", base: "📂", wantDocID: 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := mustStickers(t, r, ctx, tt.base, 0).(*tg.MessagesStickers)
			got := mustStickers(t, r, ctx, tt.emoticon, 0)
			ids := stickerDocIDs(t, got)
			if len(ids) != 1 || ids[0] != tt.wantDocID {
				t.Fatalf("%q stickers = %v, want [%d]", tt.emoticon, ids, tt.wantDocID)
			}
			full := got.(*tg.MessagesStickers)
			if full.Hash == 0 || full.Hash != base.Hash {
				t.Fatalf("%q hash = %d, base %q hash = %d", tt.emoticon, full.Hash, tt.base, base.Hash)
			}
			if again, err := r.onMessagesGetStickers(ctx, &tg.MessagesGetStickersRequest{
				Emoticon: tt.emoticon,
				Hash:     full.Hash,
			}); err != nil {
				t.Fatalf("getStickers %q hash: %v", tt.emoticon, err)
			} else if _, ok := again.(*tg.MessagesStickersNotModified); !ok {
				t.Fatalf("getStickers %q with matching hash = %T, want NotModified", tt.emoticon, again)
			}
		})
	}

	if ids := stickerDocIDs(t, mustStickers(t, r, ctx, "👋🔥", 0)); len(ids) != 0 {
		t.Fatalf("ordinary compound emoji stickers = %v, want empty", ids)
	}
}

// TestMessagesGetStickersGreetingCategoryIsBounded 固定 greeting 与普通 👋 搜索的
// 边界：每个贴纸集只贡献一个 greeting 代表项，且启动预取目录总数有界；普通搜索
// 不受影响，避免为了优化启动资源而缩窄用户主动搜索结果。
func TestMessagesGetStickersGreetingCategoryIsBounded(t *testing.T) {
	docs := make(map[int64]domain.Document)
	sets := make([]domain.StickerSet, 0, maxGreetingStickers+4)
	for i := 0; i < maxGreetingStickers+4; i++ {
		first := int64(10_000 + i*2)
		second := first + 1
		docs[first] = domain.Document{ID: first, AccessHash: first + 100_000, DCID: 2}
		docs[second] = domain.Document{ID: second, AccessHash: second + 100_000, DCID: 2}
		sets = append(sets, domain.StickerSet{
			ID:          int64(1_000 + i),
			Kind:        domain.StickerSetKindStickers,
			DocumentIDs: []int64{first, second},
			Packs: []domain.StickerPack{{
				Emoticon:    "👋",
				DocumentIDs: []int64{first, second},
			}},
		})
	}
	r := New(Config{}, Deps{Files: &fakeFiles{
		docs: docs,
		sets: map[domain.StickerSetKind][]domain.StickerSet{
			domain.StickerSetKindStickers: sets,
		},
	}}, zaptest.NewLogger(t), clock.System)
	ctx := WithUserID(context.Background(), 1000000001)

	greeting := mustStickers(t, r, ctx, "👋⭐️", 0).(*tg.MessagesStickers)
	greetingIDs := stickerDocIDs(t, greeting)
	if len(greetingIDs) != maxGreetingStickers {
		t.Fatalf("greeting documents = %d, want bounded %d", len(greetingIDs), maxGreetingStickers)
	}
	for i, id := range greetingIDs {
		want := int64(10_000 + i*2)
		if id != want {
			t.Fatalf("greeting document[%d] = %d, want per-set representative %d", i, id, want)
		}
	}

	wave := mustStickers(t, r, ctx, "👋", 0).(*tg.MessagesStickers)
	if got, want := len(stickerDocIDs(t, wave)), (maxGreetingStickers+4)*2; got != want {
		t.Fatalf("ordinary wave search documents = %d, want full %d", got, want)
	}
	if greeting.Hash == 0 || greeting.Hash == wave.Hash {
		t.Fatalf("greeting/wave hashes = %d/%d, want independent non-zero catalogs", greeting.Hash, wave.Hash)
	}
	if cached, err := r.onMessagesGetStickers(ctx, &tg.MessagesGetStickersRequest{
		Emoticon: "👋⭐",
		Hash:     greeting.Hash,
	}); err != nil {
		t.Fatalf("get bounded greeting with hash: %v", err)
	} else if _, ok := cached.(*tg.MessagesStickersNotModified); !ok {
		t.Fatalf("bounded greeting matching hash = %T, want NotModified", cached)
	}
}

func mustStickers(t *testing.T, r *Router, ctx context.Context, emoticon string, hash int64) tg.MessagesStickersClass {
	t.Helper()
	res, err := r.onMessagesGetStickers(ctx, &tg.MessagesGetStickersRequest{Emoticon: emoticon, Hash: hash})
	if err != nil {
		t.Fatalf("getStickers %q: %v", emoticon, err)
	}
	return res
}

// TestMessagesGetStickersByCategory: a sticker-panel category tap sends all
// the category's emoji glued together (TDesktop in its own order and with
// variation selectors, Android in the group's order); the answer is the
// stickers of each of those emoji. A key that is not one category's emoji
// stays an ordinary (empty) search.
func TestMessagesGetStickersByCategory(t *testing.T) {
	r := emojiStickerRouter(t)
	ctx := WithUserID(context.Background(), 1000000001)

	// Approval: 👍 👏 👌 💪 ... -- the fixture only has 👍 stickers.
	for _, key := range []string{"👍👏👌💪", "💪👌👏👍️", "👍 👏 👌"} {
		if ids := stickerDocIDs(t, mustStickers(t, r, ctx, key, 0)); len(ids) != 2 || ids[0] != 201 || ids[1] != 202 {
			t.Fatalf("category key %q = %v, want [201 202]", key, ids)
		}
	}
	// Love ("❤" first) + a fire from another group is not a category.
	if ids := stickerDocIDs(t, mustStickers(t, r, ctx, "👍🔥", 0)); len(ids) != 0 {
		t.Fatalf("mixed key = %v, want none", ids)
	}
	// One emoji keeps its exact match.
	if ids := stickerDocIDs(t, mustStickers(t, r, ctx, "🔥", 0)); len(ids) != 1 || ids[0] != 301 {
		t.Fatalf("🔥 = %v, want [301]", ids)
	}
}

func TestStickerCategoryEmoticons(t *testing.T) {
	if got := stickerCategoryEmoticons("❤😍"); len(got) == 0 || got[0] != "❤" {
		t.Fatalf("love key = %q, want the Love group", got)
	}
	for _, key := range []string{"", "❤", "❤x", "abc"} {
		if got := stickerCategoryEmoticons(key); got != nil {
			t.Fatalf("stickerCategoryEmoticons(%q) = %q, want nil", key, got)
		}
	}
}

func emojiSearchRouter(t *testing.T) *Router {
	t.Helper()
	r := emojiStickerRouter(t)
	files := r.deps.Files.(*fakeFiles)
	for id := int64(601); id <= 604; id++ {
		files.docs[id] = domain.Document{ID: id, AccessHash: id, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrCustomEmoji}}}
	}
	files.docs[605] = domain.Document{ID: 605, AccessHash: 605, MimeType: "application/x-tgsticker", Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrCustomEmoji}}}
	files.sets[domain.StickerSetKindSystem] = []domain.StickerSet{
		{ID: 30, Hash: 4, Emojis: true, SystemKey: domain.StickerSetSystemKeyEmojiDefaultStatuses, Packs: []domain.StickerPack{
			{Emoticon: "💼", DocumentIDs: []int64{605}},
		}},
		{ID: 31, Hash: 5, SystemKey: "animated_emoji", Packs: []domain.StickerPack{
			{Emoticon: "💼", DocumentIDs: []int64{201}}, // not custom emoji: never in emoji search
		}},
	}
	files.sets[domain.StickerSetKindEmoji] = []domain.StickerSet{
		{ID: 20, Hash: 3, Packs: []domain.StickerPack{
			{Emoticon: "💼", DocumentIDs: []int64{601}},
			{Emoticon: "🍔", DocumentIDs: []int64{602}},
			{Emoticon: "👍", DocumentIDs: []int64{603}},
			{Emoticon: "🙋‍♂️", DocumentIDs: []int64{604}},
		}},
	}
	return r
}

func foundStickerIDs(t *testing.T, res tg.MessagesFoundStickersClass) ([]int64, int) {
	t.Helper()
	found, ok := res.(*tg.MessagesFoundStickers)
	if !ok {
		t.Fatalf("res = %T, want *tg.MessagesFoundStickers", res)
	}
	ids := make([]int64, 0, len(found.Stickers))
	for _, d := range found.Stickers {
		ids = append(ids, d.(*tg.Document).ID)
	}
	next, _ := found.GetNextOffset()
	return ids, next
}

// TestMessagesSearchStickersByEmoji: TDesktop's category taps in the sticker
// panel (stickers) and in the emoji-status / profile-photo pickers (emojis
// flag) call messages.searchStickers with the category's emoji in emoticon
// and q; the answer is the stickers / custom emoji of those emoji.
func TestMessagesSearchStickersByEmoji(t *testing.T) {
	r := emojiSearchRouter(t)
	ctx := WithUserID(context.Background(), 1000000001)

	res, err := r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{
		Q: "👍 🔥", Emoticon: "🔥👍️", LangCode: []string{"en"}, Limit: 50,
	})
	if err != nil {
		t.Fatalf("searchStickers: %v", err)
	}
	if ids, next := foundStickerIDs(t, res); len(ids) != 3 || ids[0] != 301 || ids[1] != 201 || ids[2] != 202 || next != 0 {
		t.Fatalf("stickers = %v next=%d, want [301 201 202] next=0", ids, next)
	}
	hash := res.(*tg.MessagesFoundStickers).Hash
	if again, err := r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{Emoticon: "🔥👍", Hash: hash}); err != nil {
		t.Fatalf("searchStickers hash: %v", err)
	} else if _, ok := again.(*tg.MessagesFoundStickersNotModified); !ok {
		t.Fatalf("same hash = %T, want NotModified", again)
	}

	// Pages.
	res, _ = r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{Emoticon: "🔥👍", Limit: 2})
	if ids, next := foundStickerIDs(t, res); len(ids) != 2 || next != 2 {
		t.Fatalf("page 1 = %v next=%d, want 2 ids next=2", ids, next)
	}
	res, _ = r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{Emoticon: "🔥👍", Offset: 2, Limit: 2})
	if ids, next := foundStickerIDs(t, res); len(ids) != 1 || ids[0] != 202 || next != 0 {
		t.Fatalf("page 2 = %v next=%d, want [202] next=0", ids, next)
	}

	// Custom emoji (status picker): emoji with a ZWJ sequence and VS16.
	res, err = r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{
		Emojis: true, Q: "💼 🍔", Emoticon: "🙋‍♂️💼🍔",
	})
	if err != nil {
		t.Fatalf("searchStickers emojis: %v", err)
	}
	if ids, _ := foundStickerIDs(t, res); len(ids) != 4 || ids[0] != 604 || ids[1] != 601 || ids[2] != 605 || ids[3] != 602 {
		t.Fatalf("custom emoji = %v, want [604 601 605 602] (with the default-statuses set)", ids)
	}

	// Words alone find nothing.
	res, _ = r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{Q: "cat"})
	if ids, _ := foundStickerIDs(t, res); len(ids) != 0 {
		t.Fatalf("word search = %v, want none", ids)
	}
}

func TestMessagesSearchCustomEmojiByEmoji(t *testing.T) {
	r := emojiSearchRouter(t)
	ctx := WithUserID(context.Background(), 1000000001)
	res, err := r.onMessagesSearchCustomEmoji(ctx, &tg.MessagesSearchCustomEmojiRequest{Emoticon: "🍔👍💼"})
	if err != nil {
		t.Fatalf("searchCustomEmoji: %v", err)
	}
	list, ok := res.(*tg.EmojiList)
	if !ok || len(list.DocumentID) != 4 || list.DocumentID[0] != 602 || list.DocumentID[1] != 603 || list.DocumentID[2] != 601 || list.DocumentID[3] != 605 {
		t.Fatalf("searchCustomEmoji = %#v, want [602 603 601 605]", res)
	}
	if again, _ := r.onMessagesSearchCustomEmoji(ctx, &tg.MessagesSearchCustomEmojiRequest{Emoticon: "🍔👍💼", Hash: list.Hash}); again == nil {
		t.Fatal("nil result")
	} else if _, ok := again.(*tg.EmojiListNotModified); !ok {
		t.Fatalf("same hash = %T, want NotModified", again)
	}
	if res, _ := r.onMessagesSearchCustomEmoji(ctx, &tg.MessagesSearchCustomEmojiRequest{Emoticon: "🦄"}); len(res.(*tg.EmojiList).DocumentID) != 0 {
		t.Fatalf("unknown emoji = %#v, want empty", res)
	}
}

func TestSplitIndexedEmoji(t *testing.T) {
	byEmoji := map[string][]int64{"👍": {1}, "🙋‍♂": {2}, "🙋": {3}}
	got := splitIndexedEmoji(normalizeStickerEmoticon("x 🙋‍♂️👍 🙋 🦄"), byEmoji, len("🙋‍♂"))
	want := []string{"🙋‍♂", "👍", "🙋"}
	if len(got) != len(want) {
		t.Fatalf("split = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("split = %q, want %q", got, want)
		}
	}
}

// TestMessagesSearchStickersAcceptsWholeCategories: TDesktop sends a tapped
// category's whole emoji list as q (and up to 32 of them glued in emoticon);
// every seeded category must pass the length checks of all three search
// methods it fires, not answer LIMIT_INVALID.
func TestMessagesSearchStickersAcceptsWholeCategories(t *testing.T) {
	r := emojiSearchRouter(t)
	ctx := WithUserID(context.Background(), 1000000001)
	var all []catalog.EmojiGroup
	for _, list := range []func() ([]catalog.EmojiGroup, int){
		catalog.EmojiGroups, catalog.EmojiStickerGroups, catalog.EmojiStatusGroups, catalog.EmojiProfilePhotoGroups,
	} {
		groups, _ := list()
		all = append(all, groups...)
	}
	if len(all) == 0 {
		t.Fatal("no seeded emoji groups")
	}
	for _, g := range all {
		if len(g.Emoticons) == 0 {
			continue // Premium: drawn by the client, never searched
		}
		q := strings.Join(g.Emoticons, " ")
		first := g.Emoticons
		if len(first) > 32 {
			first = first[:32]
		}
		emoticon := strings.Join(first, "")
		if _, err := r.onMessagesSearchStickers(ctx, &tg.MessagesSearchStickersRequest{Emojis: true, Q: q, Emoticon: emoticon, Limit: 50}); err != nil {
			t.Fatalf("searchStickers %s (%d emoji): %v", g.Title, len(g.Emoticons), err)
		}
		if _, err := r.onMessagesSearchEmojiStickerSets(ctx, &tg.MessagesSearchEmojiStickerSetsRequest{Q: q}); err != nil {
			t.Fatalf("searchEmojiStickerSets %s: %v", g.Title, err)
		}
		if _, err := r.onMessagesSearchStickerSets(ctx, &tg.MessagesSearchStickerSetsRequest{Q: q}); err != nil {
			t.Fatalf("searchStickerSets %s: %v", g.Title, err)
		}
		if _, err := r.onMessagesSearchCustomEmoji(ctx, &tg.MessagesSearchCustomEmojiRequest{Emoticon: strings.Join(g.Emoticons, "")}); err != nil {
			t.Fatalf("searchCustomEmoji %s: %v", g.Title, err)
		}
	}
}
