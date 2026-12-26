package files

import (
	"context"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

const (
	// warmBlobWorkers bounds the blob reads a warm-up keeps in flight. On a
	// remote store (S3 through a proxy) each read is a network round trip,
	// so one-at-a-time took minutes for ~1,100 small blobs.
	warmBlobWorkers = 8
	// warmBlobFailureLogLimit caps the per-blob WARN lines; the rest only
	// count toward WarmStats.Failed (a store that's down would otherwise
	// print one line per blob).
	warmBlobFailureLogLimit = 5
)

// WarmStats 汇报一次启动资源缓存预热结果。
type WarmStats struct {
	StickerSets int
	Documents   int
	// Blobs is how many small blobs were read into the byte cache, Bytes
	// their total size.
	Blobs int
	Bytes int64
	// OverBudget counts small blobs left out because the byte cache would
	// have been full (warming past it would only evict what was warmed
	// first). Failed counts blobs whose read failed and were skipped.
	OverBudget int
	Failed     int
}

// CacheWarmup is a prepared warm-up: PrepareWarmup has already filled the
// sticker-set and blob-metadata caches (Postgres only), and WarmBlobs reads
// the planned small blobs from the blob backend into the byte cache.
type CacheWarmup struct {
	s     *Service
	stats WarmStats
	// plan: blobs to read, most useful first (reactions, then system,
	// emoji, sticker and mask sets), deduplicated by object key and cut to
	// the byte cache's free budget.
	plan []domain.FileBlob
}

// Planned reports how many blobs WarmBlobs will read.
func (w *CacheWarmup) Planned() int {
	if w == nil {
		return 0
	}
	return len(w.plan)
}

// Stats returns the counts known after PrepareWarmup.
func (w *CacheWarmup) Stats() WarmStats {
	if w == nil {
		return WarmStats{}
	}
	return w.stats
}

// WarmCaches 从已持久化的 sticker/reaction 元数据预热小 blob 字节缓存与完整 sticker set 缓存。
// SeedMedia 在已有数据时会跳过导入；该方法保证普通 server 重启后历史 sticker 首次渲染也不是冷缓存。
// It is PrepareWarmup followed by WarmBlobs; the server runs the second half
// in the background so a slow blob store doesn't hold up startup.
func (s *Service) WarmCaches(ctx context.Context) (WarmStats, error) {
	w, err := s.PrepareWarmup(ctx)
	if err != nil {
		return w.Stats(), err
	}
	return w.WarmBlobs(ctx)
}

// PrepareWarmup fills the full sticker-set cache and the blob metadata cache
// from Postgres (a few queries, no blob backend reads) and plans the byte
// warm-up. It stays on the startup path on purpose: a set snapshot put into
// the cache after the listeners open could overwrite a newer one written by
// a concurrent sticker-set edit.
func (s *Service) PrepareWarmup(ctx context.Context) (*CacheWarmup, error) {
	w := &CacheWarmup{s: s}
	// 第一阶段：收集所有待预热文档（reaction + 贴纸集），按 doc ID 去重；顺序即预热优先级。
	seenDocs := make(map[int64]struct{})
	docs := make([]domain.Document, 0, 256)
	collect := func(doc domain.Document) {
		if doc.ID == 0 {
			return
		}
		if _, ok := seenDocs[doc.ID]; ok {
			return
		}
		seenDocs[doc.ID] = struct{}{}
		docs = append(docs, doc)
	}
	// Reactions first: every chat with reactions shows them.
	reactions, err := s.media.ListAvailableReactions(ctx)
	if err != nil {
		return w, err
	}
	reactionIDs := make([]int64, 0, len(reactions)*4)
	for _, reaction := range reactions {
		reactionIDs = append(reactionIDs, reaction.DocumentIDs()...)
	}
	reactionIDs = orderedUniqueIDs(reactionIDs)
	reactionDocs, err := s.media.GetDocuments(ctx, reactionIDs)
	if err != nil {
		return w, err
	}
	for _, doc := range orderDocuments(reactionDocs, reactionIDs) {
		collect(doc)
	}
	// Then the built-in system sets (animated emoji, dice, statuses), then
	// custom emoji, stickers and masks.
	for _, kind := range []domain.StickerSetKind{
		domain.StickerSetKindSystem,
		domain.StickerSetKindEmoji,
		domain.StickerSetKindStickers,
		domain.StickerSetKindMasks,
	} {
		sets, err := s.media.ListStickerSets(ctx, kind)
		if err != nil {
			return w, err
		}
		for _, set := range sets {
			setDocs, err := s.media.GetDocuments(ctx, set.DocumentIDs)
			if err != nil {
				return w, err
			}
			ordered := orderDocuments(setDocs, set.DocumentIDs)
			s.stickerSetCache.put(set, ordered)
			w.stats.StickerSets++
			for _, doc := range ordered {
				collect(doc)
			}
		}
	}
	w.stats.Documents = len(docs)

	// 第二阶段：一发 ANY 查询批量取所有 location key 的 blob 元数据，替代过去逐个
	// GetFileBlob 的启动期 N+1（~2400 个 blob 各打一次 PG → 一次往返）。
	keys := make([]string, 0, len(docs)*2)
	for _, doc := range docs {
		keys = append(keys, blobLocationKeys(doc)...)
	}
	blobs, err := s.media.GetFileBlobs(ctx, keys)
	if err != nil {
		return w, err
	}
	// 第三阶段：填充元数据缓存，并按优先级规划要读入字节缓存的小 blob，不超出字节缓存的剩余预算。
	// The plan stops at the first blob that no longer fits, so what gets
	// warmed is always a prefix of the priority order.
	budget := s.byteCache.free()
	var planned int64
	seenObjects := make(map[string]struct{}, len(keys))
	full := false
	for _, key := range keys {
		blob, ok := blobs[key]
		if !ok {
			continue
		}
		s.blobCache.put(key, blob)
		if blob.Size <= 0 || blob.Size > blobBytesCacheMaxEntryBytes {
			continue
		}
		if _, ok := seenObjects[blob.ObjectKey]; ok {
			continue
		}
		seenObjects[blob.ObjectKey] = struct{}{}
		if s.byteCache.has(blob.ObjectKey) {
			continue
		}
		if full || planned+blob.Size > budget {
			full = true
			w.stats.OverBudget++
			continue
		}
		planned += blob.Size
		w.plan = append(w.plan, blob)
	}
	return w, nil
}

// WarmBlobs reads the planned blobs into the byte cache with a few workers.
// A failed read is logged (the first few), counted and skipped; only a
// cancelled ctx (shutdown) ends it early, returning ctx's error.
func (w *CacheWarmup) WarmBlobs(ctx context.Context) (WarmStats, error) {
	if w == nil {
		return WarmStats{}, nil
	}
	stats := w.stats
	if len(w.plan) == 0 {
		return stats, ctx.Err()
	}
	workers := warmBlobWorkers
	if workers > len(w.plan) {
		workers = len(w.plan)
	}
	jobs := make(chan domain.FileBlob)
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for blob := range jobs {
				if ctx.Err() != nil {
					continue
				}
				n, err := w.s.warmBlobBytes(ctx, blob)
				mu.Lock()
				switch {
				case err != nil && ctx.Err() == nil:
					stats.Failed++
					if stats.Failed <= warmBlobFailureLogLimit {
						w.s.log.Warn("media cache warmup: blob read failed, skipped",
							zap.String("location_key", blob.LocationKey),
							zap.String("backend", string(blob.Backend)),
							zap.Error(err))
					}
				case err == nil && n > 0:
					stats.Blobs++
					stats.Bytes += int64(n)
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for _, blob := range w.plan {
		select {
		case jobs <- blob:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	return stats, ctx.Err()
}

// orderedUniqueIDs drops zero and repeated ids, keeping first-seen order.
func orderedUniqueIDs(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// blobLocationKeys 返回一个文档需预热的全部 location key（主体 + 可下载缩略图）。
func blobLocationKeys(doc domain.Document) []string {
	if doc.ID == 0 {
		return nil
	}
	keys := make([]string, 0, 1+len(doc.Thumbs))
	keys = append(keys, fmt.Sprintf("doc:%d", doc.ID))
	for _, thumb := range doc.Thumbs {
		if !thumb.Downloadable() {
			continue
		}
		keys = append(keys, fmt.Sprintf("doc:%d:%s", doc.ID, thumb.Type))
	}
	return keys
}

// warmBlobBytes 把小 blob 的全量字节读入 byteCache（大 blob 跳过，仍由 GetRange 分段读）。
// 返回实际写入字节缓存的字节数（0 = 未写入）。
func (s *Service) warmBlobBytes(ctx context.Context, blob domain.FileBlob) (int, error) {
	if blob.Size <= 0 || blob.Size > blobBytesCacheMaxEntryBytes || s.byteCache.has(blob.ObjectKey) {
		return 0, nil
	}
	backend, err := s.backendFor(blob.Backend)
	if err != nil {
		// Warmup is a pure optimization; a blob left on a backend that's no
		// longer configured just stays uncached here -- GetFile's own
		// backendFor call surfaces the real error if it's ever requested.
		return 0, nil
	}
	// One read of up to max+1 bytes: the backend reports the real total, so a
	// blob bigger than its row claims is noticed and left uncached.
	data, total, err := backend.GetRange(ctx, blob.ObjectKey, 0, blobBytesCacheMaxEntryBytes+1)
	if err != nil {
		return 0, fmt.Errorf("read blob %q: %w", blob.LocationKey, err)
	}
	if total <= blobBytesCacheMaxEntryBytes && int64(len(data)) == total {
		s.byteCache.put(blob.ObjectKey, data)
		return len(data), nil
	}
	return 0, nil
}
