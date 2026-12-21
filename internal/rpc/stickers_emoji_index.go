package rpc

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/seed/catalog"
)

// messages.getStickers(emoticon)：按 emoji 返回匹配的贴纸。emoji→贴纸映射来自各
// 贴纸集的 Packs（Emoticon→DocumentIDs）。为避免每次请求都 ListStickerSets + 遍历
// packs，用一个进程级 TTL 缓存索引；命中 hash 时返回 *NotModified 不解析任何文档。

const (
	// emojiStickerIndexTTL：贴纸集 seed 后基本静态，TTL 内复用索引免重复 PG 查询。
	// 安装/归档贴纸集后索引最多滞后该时长（贴纸搜索可接受）。
	emojiStickerIndexTTL = 5 * time.Minute
	// maxStickersPerEmoji 限制单个 emoji 返回的贴纸数。
	maxStickersPerEmoji = 100
	// maxGreetingStickers 限制官方客户端 greeting 类别的启动预取集合。普通 👋
	// 搜索仍保留完整结果；特殊 👋⭐ 类别只取不同贴纸集的代表项，避免客户端每次
	// 启动在几十个普通 wave pack 之间随机命中并逐步下载整个目录。
	maxGreetingStickers = 12
	// greetingStickerCategoryKey 是去掉 variation selector 后的官方 greeting 标记。
	greetingStickerCategoryKey = "👋⭐"
)

// emojiStickerIndex 是 emoji→贴纸文档 id 的 TTL 缓存索引。
type emojiStickerIndex struct {
	mu      sync.RWMutex
	now     func() time.Time
	ttl     time.Duration
	builtAt time.Time
	ready   bool
	byEmoji map[string][]int64
}

func newEmojiStickerIndex(now func() time.Time) *emojiStickerIndex {
	return &emojiStickerIndex{now: now, ttl: emojiStickerIndexTTL, byEmoji: map[string][]int64{}}
}

// lookup 返回某 emoji 的贴纸文档 id；索引未建或过期时用 build 重建。
func (idx *emojiStickerIndex) lookup(emoticon string, build func() map[string][]int64) []int64 {
	return append([]int64(nil), idx.snapshot(build)[emoticon]...)
}

// snapshot returns the whole emoji→ids map, rebuilding it with build when it
// is missing or stale. The map is never written after it is swapped in, so
// callers may read it without the lock (and must not modify it).
// perf：重建在锁外执行（build 读目录缓存，I/O 不在临界区），避免 TTL 过期点把所有
// 并发请求堵在互斥锁上。并发 stale 请求可能各自 build 一次（目录缓存自身 singleflight
// 去重 PG，pack 遍历重复但廉价）。build 返回 nil（如目录读失败）时保留旧索引。
func (idx *emojiStickerIndex) snapshot(build func() map[string][]int64) map[string][]int64 {
	idx.mu.RLock()
	fresh := idx.ready && idx.now().Sub(idx.builtAt) < idx.ttl
	if fresh {
		out := idx.byEmoji
		idx.mu.RUnlock()
		return out
	}
	idx.mu.RUnlock()

	next := build() // 锁外重建

	idx.mu.Lock()
	defer idx.mu.Unlock()
	// 复查：可能已有并发者在锁外重建并先一步换入。
	stillStale := !idx.ready || idx.now().Sub(idx.builtAt) >= idx.ttl
	if stillStale && next != nil {
		idx.byEmoji = next
		idx.builtAt = idx.now()
		idx.ready = true
	}
	return idx.byEmoji
}

// normalizeStickerEmoticon 去掉变体选择符（U+FE0F/U+FE0E）并裁剪空白，使客户端发的
// "👍️"（带 VS16）能匹配 pack 里的 "👍"。
func normalizeStickerEmoticon(e string) string {
	e = strings.ReplaceAll(e, "️", "")
	e = strings.ReplaceAll(e, "︎", "")
	return strings.TrimSpace(e)
}

// normalizeStickerSearchEmoticon 解析官方客户端通过 messages.getStickers
// 传递的特殊贴纸类别标记。TDesktop、DrKLO Android 与 Telegram-iOS 都使用
// wave+star 获取 greeting、double-star 获取 premium preview、folder+star 获取
// premium/cloud catalog；它们不是普通复合 emoji。greeting 在索引中维护独立的
// 有界代表集合，另外两个类别仍映射到 seed pack 的基础键。
//
// 只匹配这三个完整标记，不能把任意复合 emoji 拆分成单个 emoji，否则会改变普通
// sticker search 的精确匹配语义。先去掉 variation selector，可同时接纳三端的
// Unicode 表示差异。
func normalizeStickerSearchEmoticon(e string) string {
	e = normalizeStickerEmoticon(e)
	switch e {
	case greetingStickerCategoryKey:
		return greetingStickerCategoryKey
	case "⭐⭐":
		return "⭐"
	case "📂⭐":
		return "📂"
	default:
		return e
	}
}

func (r *Router) onMessagesGetStickers(ctx context.Context, req *tg.MessagesGetStickersRequest) (tg.MessagesStickersClass, error) {
	if req == nil || r.deps.Files == nil || r.emojiStickers == nil {
		return &tg.MessagesStickers{Hash: 0, Stickers: []tg.DocumentClass{}}, nil
	}
	searchKey := normalizeStickerSearchEmoticon(req.Emoticon)
	build := func() map[string][]int64 {
		return r.buildEmojiStickerIndex(ctx, domain.StickerSetKindStickers)
	}
	docIDs := r.emojiStickers.lookup(searchKey, build)
	if len(docIDs) == 0 {
		// A sticker-panel category tap asks for all the category's emoji at
		// once: the stickers of each, in the category's order.
		seen := make(map[int64]struct{})
		for _, e := range stickerCategoryEmoticons(searchKey) {
			for _, id := range r.emojiStickers.lookup(e, build) {
				if _, ok := seen[id]; !ok {
					seen[id] = struct{}{}
					docIDs = append(docIDs, id)
				}
			}
		}
	}
	limit := maxStickersPerEmoji
	if searchKey == greetingStickerCategoryKey {
		limit = maxGreetingStickers
	}
	if len(docIDs) > limit {
		docIDs = docIDs[:limit]
	}
	catalogHash := int64(tdesktopCountHash(docIDs))
	if req.Hash != 0 && req.Hash == catalogHash {
		// perf 短路：与客户端缓存一致，不解析任何文档。
		// 硬契约：仅在 hash!=0 时可返回 NotModified——DrKLO premium 预览贴纸预取发
		// hash=0 且无条件强转 TL_messages_stickers，对 notModified 会 ClassCastException
		// 闪退；hash=0 一律走下方完整响应。勿"优化"成对 hash=0 也返回 NotModified。
		return &tg.MessagesStickersNotModified{}, nil
	}
	if len(docIDs) == 0 {
		return &tg.MessagesStickers{Hash: catalogHash, Stickers: []tg.DocumentClass{}}, nil
	}
	docs, err := r.deps.Files.GetDocuments(ctx, docIDs)
	if err != nil {
		return nil, internalErr()
	}
	byID := documentsByID(docs)
	ordered := make([]domain.Document, 0, len(docIDs))
	for _, id := range docIDs { // 保持索引顺序
		if d, ok := byID[id]; ok {
			ordered = append(ordered, d)
		}
	}
	return &tg.MessagesStickers{Hash: catalogHash, Stickers: tgDocuments(ordered)}, nil
}

// stickerCategoryEmoticons recognises the messages.getStickers emoticon the
// clients send for a sticker-panel category (messages.getEmojiStickerGroups):
// the category's emoji glued together (TDesktop in its own order, without
// the emoji it cannot draw; Android in the group's order). It returns the
// category's emoticons, normalized, when key is made only of the emoticons
// of one group (at least two of them), else nil -- a single emoji is an
// ordinary search.
func stickerCategoryEmoticons(key string) []string {
	key = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, key)
	if key == "" {
		return nil
	}
	groups, _ := catalog.EmojiStickerGroups()
	var best []string
	bestTokens := 0
	for _, g := range groups {
		emoticons := make([]string, 0, len(g.Emoticons))
		for _, e := range g.Emoticons {
			if n := normalizeStickerEmoticon(e); n != "" {
				emoticons = append(emoticons, n)
			}
		}
		if tokens := countEmoticonTokens(key, emoticons); tokens >= 2 && tokens > bestTokens {
			best, bestTokens = emoticons, tokens
		}
	}
	return best
}

// countEmoticonTokens splits s into emoticons from the list, longest match
// first, and returns how many it took; 0 when s holds anything else.
func countEmoticonTokens(s string, emoticons []string) int {
	byLength := append([]string(nil), emoticons...)
	sort.SliceStable(byLength, func(i, j int) bool { return len(byLength[i]) > len(byLength[j]) })
	tokens := 0
	for s != "" {
		matched := false
		for _, e := range byLength {
			if strings.HasPrefix(s, e) {
				s = s[len(e):]
				tokens++
				matched = true
				break
			}
		}
		if !matched {
			return 0
		}
	}
	return tokens
}

// buildEmojiStickerIndex 从所有（未归档）常规贴纸集的 Packs 构建 emoji→去重有序 docIDs。
// 返回 nil 表示构建失败（保留旧索引）。
func (r *Router) buildEmojiStickerIndex(ctx context.Context, kind domain.StickerSetKind) map[string][]int64 {
	// perf：从目录缓存读集（与 getAllStickers/featured 共用，TTL 内不打 PG）。
	sets := r.stickerCatalogSets(ctx, kind)
	if sets == nil {
		return nil // 目录读失败：保留旧索引（nil=不替换）
	}
	if kind == domain.StickerSetKindEmoji {
		// Custom emoji search also covers the built-in custom emoji sets
		// (default statuses, topic icons): the pickers show them too.
		var system []domain.StickerSet
		for _, s := range r.stickerCatalogSets(ctx, domain.StickerSetKindSystem) {
			if s.Emojis {
				system = append(system, s)
			}
		}
		if len(system) > 0 {
			sets = append(append([]domain.StickerSet(nil), sets...), system...)
		}
	}
	byEmoji := make(map[string][]int64)
	seen := make(map[string]map[int64]struct{})
	for _, s := range sets {
		if s.Archived {
			continue
		}
		greetingAdded := false
		for _, pack := range s.Packs {
			key := normalizeStickerEmoticon(pack.Emoticon)
			if key == "" {
				continue
			}
			dedup := seen[key]
			if dedup == nil {
				dedup = make(map[int64]struct{})
				seen[key] = dedup
			}
			for _, id := range pack.DocumentIDs {
				if id == 0 {
					continue
				}
				if _, ok := dedup[id]; ok {
					continue
				}
				dedup[id] = struct{}{}
				byEmoji[key] = append(byEmoji[key], id)
			}
			// greeting 是客户端启动预取目录，不等同于普通 👋 搜索。每个贴纸集
			// 只放一个代表项，随后在响应边界再限制总数；这样既保留多样性，也
			// 不会把所有普通 wave sticker 暴露为启动资源候选。
			if kind == domain.StickerSetKindStickers && key == "👋" && !greetingAdded {
				greetingSeen := seen[greetingStickerCategoryKey]
				if greetingSeen == nil {
					greetingSeen = make(map[int64]struct{})
					seen[greetingStickerCategoryKey] = greetingSeen
				}
				for _, id := range pack.DocumentIDs {
					if id == 0 {
						continue
					}
					if _, ok := greetingSeen[id]; ok {
						continue
					}
					greetingSeen[id] = struct{}{}
					byEmoji[greetingStickerCategoryKey] = append(byEmoji[greetingStickerCategoryKey], id)
					greetingAdded = true
					break
				}
			}
		}
	}
	return byEmoji
}

// emojiSearchIndex returns the emoji→documents index for regular stickers or,
// with emojis, for custom emoji, with the builder that refreshes it.
func (r *Router) emojiSearchIndex(ctx context.Context, emojis bool) (*emojiStickerIndex, func() map[string][]int64) {
	if emojis {
		return r.customEmojiIndex, func() map[string][]int64 {
			return r.buildEmojiStickerIndex(ctx, domain.StickerSetKindEmoji)
		}
	}
	return r.emojiStickers, func() map[string][]int64 {
		return r.buildEmojiStickerIndex(ctx, domain.StickerSetKindStickers)
	}
}

// emojiSearchDocIDs returns the documents of every emoji found in texts, in
// order and without repeats. The clients put the emoji to search for in
// messages.searchStickers' emoticon (a category tap: all the category's
// emoji glued together; a typed word: the emoji its keywords give) and in q
// (a category tap: the same emoji separated by spaces); words are skipped.
func (r *Router) emojiSearchDocIDs(ctx context.Context, emojis bool, texts ...string) []int64 {
	idx, build := r.emojiSearchIndex(ctx, emojis)
	if idx == nil {
		return nil
	}
	byEmoji := idx.snapshot(build)
	if len(byEmoji) == 0 {
		return nil
	}
	maxKey := 0
	for k := range byEmoji {
		if len(k) > maxKey {
			maxKey = len(k)
		}
	}
	var out []int64
	seen := make(map[int64]struct{})
	for _, text := range texts {
		for _, e := range splitIndexedEmoji(normalizeStickerEmoticon(text), byEmoji, maxKey) {
			for _, id := range byEmoji[e] {
				if _, ok := seen[id]; !ok {
					seen[id] = struct{}{}
					out = append(out, id)
				}
			}
		}
	}
	return out
}

// splitIndexedEmoji walks s and takes, at each position, the longest index
// key that starts there; anything else (spaces, words, unknown emoji) is
// stepped over one rune at a time.
func splitIndexedEmoji(s string, byEmoji map[string][]int64, maxKey int) []string {
	var out []string
	for i := 0; i < len(s); {
		taken := 0
		for l := min(maxKey, len(s)-i); l > 0; l-- {
			if i+l < len(s) && !utf8.RuneStart(s[i+l]) {
				continue // not a whole rune; no key can match
			}
			if _, ok := byEmoji[s[i:i+l]]; ok {
				taken = l
				break
			}
		}
		if taken > 0 {
			out = append(out, s[i:i+taken])
			i += taken
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return out
}

// emojiSearchPage cuts one page out of ids and loads its documents in order.
// next is the offset of the following page, 0 when this is the last one.
func (r *Router) emojiSearchPage(ctx context.Context, ids []int64, offset, limit int) (docs []domain.Document, next int, err error) {
	if limit <= 0 || limit > maxSearchResultsLimit {
		limit = maxSearchResultsLimit
	}
	if offset >= len(ids) {
		return nil, 0, nil
	}
	end := min(offset+limit, len(ids))
	page := ids[offset:end]
	if end < len(ids) {
		next = end
	}
	loaded, err := r.deps.Files.GetDocuments(ctx, page)
	if err != nil {
		return nil, 0, err
	}
	byID := documentsByID(loaded)
	docs = make([]domain.Document, 0, len(page))
	for _, id := range page {
		if d, ok := byID[id]; ok {
			docs = append(docs, d)
		}
	}
	return docs, next, nil
}
