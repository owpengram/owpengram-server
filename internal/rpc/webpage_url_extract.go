package rpc

import (
	"context"
	"strings"
	"unicode/utf16"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
	"telesrv/internal/links"
)

// URL span detection itself (scheme URLs, bare domains with a public-suffix
// TLD check, trailing punctuation) lives in domain.DetectURLByteSpans so
// server-composed messages (admin broadcasts, system notices) share exactly
// these rules. This file keeps the RPC-side projections: TL entities, byte
// spans for the mention scanner, and link-preview candidate selection.

// urlTrailingPunct 是不属于 URL 的句末标点（'/' 是合法路径末尾，保留）。
const urlTrailingPunct = domain.URLTrailingPunct

type byteSpan struct {
	start  int
	end    int
	scheme string
}

func rawURLByteSpans(message string) []byteSpan {
	spans := domain.DetectURLByteSpans(message)
	if len(spans) == 0 {
		return nil
	}
	out := make([]byteSpan, 0, len(spans))
	for _, span := range spans {
		out = append(out, byteSpan{start: span.Start, end: span.End, scheme: span.Scheme})
	}
	return out
}

// detectURLEntities 服务端扫描消息文本生成 url 高亮实体（MessageEntityURL）。裸域名
// URL（github.com/@alice）按官方客户端行为接纳；带 scheme URL 除 http(s) 外，仅接受当前
// Router 配置允许的 app-link scheme/host。偏移/长度按 UTF-16 码元（Telegram 实体口径）。
// 自定义 scheme 只参与 entity，不改变网页预览的 http(s) 边界。
func detectURLEntities(message string, appLinks links.AppLinkBuilder) []tg.MessageEntityClass {
	detected := domain.DetectURLMessageEntities(message, appLinks.AcceptsEntityURL)
	if len(detected) == 0 {
		return nil
	}
	out := make([]tg.MessageEntityClass, 0, len(detected))
	for _, entity := range detected {
		out = append(out, &tg.MessageEntityURL{Offset: entity.Offset, Length: entity.Length})
	}
	return out
}

func bareURLCandidateValid(raw string) bool {
	return domain.BareURLCandidateValid(raw)
}

// firstPreviewableURL 从消息文本+实体中提取首个可预览链接，用于链接预览；裸域名会按
// https:// 规范化：
//   - MessageEntityTextURL：URL 直接在实体里（markdown 风格 [text](url)）。
//   - MessageEntityURL：URL 是文本里 [offset,offset+length) 的子串（Telegram 实体偏移以
//     UTF-16 码元计，需按 UTF-16 切片，不能按 rune/byte）。
//   - 回退：实体里没有 URL 时扫描原始文本。DrKLO 发送时带 url 实体，但 TDesktop 等客户端
//     不带、依赖服务端检测原始文本里的链接（与官方服务端行为一致），故必须扫文本兜底。
//
// 取出现顺序的第一个合法链接（与官方"预览第一条链接"一致）。无可预览链接返回 ok=false。
func firstPreviewableURL(message string, entities []tg.MessageEntityClass) (string, bool) {
	var units []uint16 // 惰性：仅遇到 MessageEntityURL（需按 UTF-16 偏移切片）时才编码全文。
	for _, entity := range entities {
		var candidate string
		switch e := entity.(type) {
		case *tg.MessageEntityTextURL:
			candidate = e.URL // URL 内联，无需切文本。
		case *tg.MessageEntityURL:
			if units == nil {
				units = utf16.Encode([]rune(message))
			}
			candidate = sliceUTF16(units, e.Offset, e.Length)
		default:
			continue
		}
		if normalized, ok := normalizePreviewURLCandidate(candidate); ok {
			return normalized, true
		}
	}
	// 回退扫原始文本：绝大多数消息无链接，无 URL 触发字符则直接跳过正则与分配。
	// firstURLInText 会继续限定为 http(s)/裸域名，自定义 app-link 永不进入网页预览。
	if !strings.Contains(message, "://") && !strings.Contains(message, ".") {
		return "", false
	}
	if raw, ok := firstURLInText(message); ok {
		return raw, true
	}
	return "", false
}

func normalizePreviewURLCandidate(candidate string) (string, bool) {
	candidate = strings.TrimRight(strings.TrimSpace(candidate), urlTrailingPunct)
	if normalized, ok := domain.NormalizeWebPageURL(candidate); ok {
		return normalized, true
	}
	if !bareURLCandidateValid(candidate) {
		return "", false
	}
	return domain.NormalizeWebPageURL("https://" + candidate)
}

// firstURLInText 扫描原始文本里的首个可预览 http(s)/裸域名链接，剥掉句末标点。
func firstURLInText(message string) (string, bool) {
	for _, span := range rawURLByteSpans(message) {
		raw := message[span.start:span.end]
		if normalized, ok := normalizePreviewURLCandidate(raw); ok {
			return normalized, true
		}
	}
	return "", false
}

// sliceUTF16 按 UTF-16 码元偏移/长度从已编码序列取子串；越界返回空串。
func sliceUTF16(units []uint16, offset, length int) string {
	if offset < 0 || length <= 0 || offset > len(units) || length > len(units)-offset {
		return ""
	}
	return strings.TrimSpace(string(utf16.Decode(units[offset : offset+length])))
}

// webPagePendingOrCachedMedia 为发送构造链接预览媒体：
//   - 若该 URL 已解析缓存（典型：客户端输入时 getWebPagePreview 已触发解析），直接挂 done
//     卡片——发送 echo 即带卡，不依赖异步 updateWebPage 换卡（官方行为；TDesktop 对自己
//     发出的消息不应用该换卡，故必须在 echo 直接带 done）。
//   - 否则挂 pending 占位，由异步 resolver 解析后经 updateWebPage 换卡。
//
// 未启用预览或 URL 不可规范化返回 nil（发送降级为无预览，不报错）。
func (r *Router) webPagePendingOrCachedMedia(ctx context.Context, rawURL string, invertMedia, forceLarge, forceSmall bool) *domain.MessageMedia {
	if page, ok := r.resolveInternalWebPage(ctx, rawURL); ok {
		page.ForceLargeMedia = forceLarge
		page.ForceSmallMedia = forceSmall
		return &domain.MessageMedia{Kind: domain.MessageMediaKindWebPage, InvertMedia: invertMedia, WebPage: &page}
	}
	if r.deps.Files == nil || !r.deps.Files.WebPagePreviewEnabled() {
		return nil
	}
	normalized, ok := normalizePreviewURLCandidate(rawURL)
	if !ok {
		return nil
	}
	if page, found := r.deps.Files.LookupWebPage(ctx, normalized); found {
		if page.State == domain.MessageWebPageStateEmpty {
			return nil
		}
		if page.State == domain.MessageWebPageStateDone {
			page.ForceLargeMedia = forceLarge
			page.ForceSmallMedia = forceSmall
			return &domain.MessageMedia{Kind: domain.MessageMediaKindWebPage, InvertMedia: invertMedia, WebPage: &page}
		}
	}
	return &domain.MessageMedia{
		Kind:        domain.MessageMediaKindWebPage,
		InvertMedia: invertMedia,
		WebPage: &domain.MessageWebPage{
			State: domain.MessageWebPageStatePending,
			ID:    domain.WebPageURLHash(normalized),
			URL:   normalized,
			// date 是客户端重新拉取 pending 消息的绝对截止时间。TDesktop/DrKLO 在
			// date<=now 时立即重取；若 resolver 此时仍运行，TDesktop 会把占位记成 sticky
			// failed，后到的 done update 也不会重新显示卡片。
			Date:            int(r.clock.Now().Add(webPagePendingLifetime).Unix()),
			ForceLargeMedia: forceLarge,
			ForceSmallMedia: forceSmall,
		},
	}
}

// webPageMediaFromText 为文本发送构造链接预览媒体：no_webpage 抑制；否则取首个可预览 URL。
func (r *Router) webPageMediaFromText(ctx context.Context, message string, entities []tg.MessageEntityClass, noWebpage, invertMedia bool) *domain.MessageMedia {
	if noWebpage {
		return nil
	}
	rawURL, ok := firstPreviewableURL(message, entities)
	if !ok {
		return nil
	}
	return r.webPagePendingOrCachedMedia(ctx, rawURL, invertMedia, false, false)
}
