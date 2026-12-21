package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// The set page shows the set's own pictures. They are served by
// /_public/sticker/{shortName}/{docID}[/thumb], which only answers for a
// document that belongs to that (non-deleted) set — there is no generic
// "document by id" download here.
const (
	// maxSetPreviewItems caps the grid; the rest is a "+N" tile. User sets
	// hold at most domain.MaxStickerSetItems (120); system sets such as
	// AnimatedEmojies hold more.
	maxSetPreviewItems = 120
	// maxPublicStickerBytes bounds a served sticker file (Telegram's own limits
	// are 512 KB static / 256 KB video; bot-made sets may be a bit larger).
	maxPublicStickerBytes = 2 << 20
	// maxPublicStickerThumbBytes bounds a served thumbnail.
	maxPublicStickerThumbBytes = 512 << 10
	// maxStickerPathBytes bounds the photoPathSize outline turned into SVG.
	maxStickerPathBytes = 4096
	publicStickerCache  = "public, max-age=86400"
)

type setPreviewItem struct {
	// ThumbURL is a small static raster (webp/png/jpeg) shown first.
	ThumbURL string
	// VideoURL is a WebM sticker, swapped in by the page script when visible.
	VideoURL string
	// ImageURL is the full static sticker (webp/png).
	ImageURL string
	// PathD is the vector outline of a sticker that has no raster thumb
	// (usually a TGS sticker), drawn in a 512x512 box.
	PathD string
	// Alt is the sticker's emoji, used as title/alt and as the last fallback.
	Alt string
	// TextColor marks custom emoji that clients tint with the text colour.
	TextColor bool
}

type setPageData struct {
	AppName      string
	Title        string
	KindLabel    string
	Subtitle     string
	Description  string
	CanonicalURL string
	HomeURL      string
	DownloadURL  string
	AppURL       template.URL
	OGImage      string
	Emoji        bool
	Items        []setPreviewItem
	More         int
}

func (h *handler) publicStickerURL(shortName string, docID int64, thumb bool) string {
	u := h.publicBaseURL + "/_public/sticker/" + url.PathEscape(shortName) + "/" + strconv.FormatInt(docID, 10)
	if thumb {
		u += "/thumb"
	}
	return u
}

// setPreviewItems builds the grid of a set page. Without a file reader the
// page has no grid (the card alone still works).
func (h *handler) setPreviewItems(set domain.StickerSet, docs []domain.Document) ([]setPreviewItem, int) {
	if h.photos == nil {
		return nil, 0
	}
	items := make([]setPreviewItem, 0, min(len(docs), maxSetPreviewItems))
	more := 0
	for _, doc := range docs {
		if doc.ID <= 0 {
			continue
		}
		if len(items) >= maxSetPreviewItems {
			more++
			continue
		}
		item := setPreviewItem{Alt: stickerAlt(doc), TextColor: set.TextColor || stickerTextColor(doc)}
		if _, _, ok := bestStickerThumb(doc); ok {
			item.ThumbURL = h.publicStickerURL(set.ShortName, doc.ID, true)
		}
		switch stickerFileKind(doc) {
		case "video":
			item.VideoURL = h.publicStickerURL(set.ShortName, doc.ID, false)
		case "image":
			item.ImageURL = h.publicStickerURL(set.ShortName, doc.ID, false)
		}
		if item.ThumbURL == "" && item.ImageURL == "" {
			item.PathD = stickerPathData(doc)
		}
		items = append(items, item)
	}
	return items, more
}

func stickerAlt(doc domain.Document) string {
	for _, attr := range doc.Attributes {
		if attr.Kind == domain.DocAttrSticker || attr.Kind == domain.DocAttrCustomEmoji {
			if alt := strings.TrimSpace(attr.Alt); alt != "" && len(alt) <= 64 {
				return alt
			}
		}
	}
	return ""
}

func stickerTextColor(doc domain.Document) bool {
	for _, attr := range doc.Attributes {
		if attr.Kind == domain.DocAttrCustomEmoji && attr.TextColor {
			return true
		}
	}
	return false
}

// stickerFileKind says how the page may show the sticker file itself:
// "video" (WebM), "image" (static WEBP/PNG) or "" (TGS/Lottie and anything
// else, which the page shows only through its thumbnail).
func stickerFileKind(doc domain.Document) string {
	switch strings.ToLower(strings.TrimSpace(doc.MimeType)) {
	case "video/webm":
		return "video"
	case "image/webp", "image/png":
		return "image"
	default:
		return ""
	}
}

// bestStickerThumb picks the largest static raster thumbnail within the size
// cap: a downloadable photoSize (stored as doc:<id>:<type>) or inline cached
// bytes.
func bestStickerThumb(doc domain.Document) (domain.PhotoSize, []byte, bool) {
	var (
		best      domain.PhotoSize
		bestBytes []byte
		bestScore int64 = -1
	)
	for _, size := range doc.Thumbs {
		if !validPhotoSizeType(size.Type) {
			continue
		}
		var inline []byte
		switch size.Kind {
		case domain.PhotoSizeKindCached:
			if len(size.Bytes) == 0 || len(size.Bytes) > maxPublicStickerThumbBytes {
				continue
			}
			inline = size.Bytes
		case domain.PhotoSizeKindDefault, domain.PhotoSizeKindProgressive:
			if size.Size > maxPublicStickerThumbBytes {
				continue
			}
		default:
			continue
		}
		score := int64(size.W) * int64(size.H)
		if score <= 0 {
			score = int64(size.Size)
		}
		if score > bestScore {
			best, bestBytes, bestScore = size, inline, score
		}
	}
	return best, bestBytes, bestScore >= 0
}

// stickerPathData decodes a photoPathSize outline into an SVG path "d"
// (the same encoding the official clients decode; 512x512 box).
func stickerPathData(doc domain.Document) string {
	const lookup = "AACAAAAHAAALMAAAQASTAVAAAZaacaaaahaaalmaaaqastava.az0123456789-,"
	for _, size := range doc.Thumbs {
		if size.Kind != domain.PhotoSizeKindPath || len(size.Bytes) == 0 || len(size.Bytes) > maxStickerPathBytes {
			continue
		}
		var sb strings.Builder
		sb.WriteByte('M')
		for _, c := range size.Bytes {
			if c >= 128+64 {
				if i := int(c) - 128 - 64; i < len(lookup) {
					sb.WriteByte(lookup[i])
				}
				continue
			}
			if c >= 128 {
				sb.WriteByte(',')
			} else if c >= 64 {
				sb.WriteByte('-')
			}
			sb.WriteString(strconv.Itoa(int(c & 63)))
		}
		sb.WriteByte('z')
		return sb.String()
	}
	return ""
}

func (h *handler) publicStickerFile(w http.ResponseWriter, r *http.Request) {
	h.servePublicSticker(w, r, false)
}

func (h *handler) publicStickerThumb(w http.ResponseWriter, r *http.Request) {
	h.servePublicSticker(w, r, true)
}

// servePublicSticker streams one picture of a public sticker set. The set is
// resolved by short name and the document must be one of its documents;
// anything else is 404, so this never serves arbitrary user files.
func (h *handler) servePublicSticker(w http.ResponseWriter, r *http.Request, thumb bool) {
	shortName := strings.TrimSpace(r.PathValue("shortName"))
	docID, err := strconv.ParseInt(r.PathValue("docID"), 10, 64)
	if err != nil || docID <= 0 || !validShortNamePath(shortName) || h.photos == nil {
		http.NotFound(w, r)
		return
	}
	set, docs, found, err := h.stickerSets.ResolveStickerSet(r.Context(), domain.StickerSetRef{
		Kind:      domain.StickerSetRefByShortName,
		ShortName: shortName,
	})
	if err != nil {
		h.logger.Error("Public sticker set lookup failed", zap.String("short_name", shortName), zap.Error(err))
		http.Error(w, "sticker set lookup failed", http.StatusInternalServerError)
		return
	}
	if !found || set.Deleted {
		http.NotFound(w, r)
		return
	}
	var doc domain.Document
	member := false
	for _, d := range docs {
		if d.ID == docID {
			doc, member = d, true
			break
		}
	}
	if !member {
		http.NotFound(w, r)
		return
	}

	var (
		data     []byte
		key      string
		limit    int
		etagPart string
	)
	if thumb {
		size, inline, ok := bestStickerThumb(doc)
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, key, limit, etagPart = inline, fmt.Sprintf("doc:%d:%s", doc.ID, size.Type), maxPublicStickerThumbBytes, "t"+size.Type
	} else {
		if stickerFileKind(doc) == "" || doc.Size > maxPublicStickerBytes {
			http.NotFound(w, r)
			return
		}
		key, limit, etagPart = fmt.Sprintf("doc:%d", doc.ID), maxPublicStickerBytes, "f"
	}
	etag := fmt.Sprintf("\"public-sticker-%d-%s\"", doc.ID, etagPart)
	if r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", publicStickerCache)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if len(data) == 0 {
		chunk, ok, err := h.photos.GetFile(r.Context(), domain.FileDownloadRequest{LocationKey: key, Limit: limit + 1})
		if err != nil {
			h.logger.Error("Read public sticker blob failed", zap.String("short_name", shortName), zap.Int64("document_id", doc.ID), zap.Error(err))
			http.Error(w, "sticker read failed", http.StatusInternalServerError)
			return
		}
		if !ok || chunk.Total <= 0 || chunk.Total > int64(limit) || int64(len(chunk.Bytes)) != chunk.Total {
			http.NotFound(w, r)
			return
		}
		data = chunk.Bytes
	}
	if len(data) == 0 || len(data) > limit {
		http.NotFound(w, r)
		return
	}
	detected := http.DetectContentType(data)
	if !safePublicStickerType(detected, thumb) {
		h.logger.Warn("Public sticker blob has an unexpected type", zap.String("short_name", shortName), zap.Int64("document_id", doc.ID), zap.String("detected_type", detected))
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", detected)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", publicStickerCache)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func safePublicStickerType(value string, thumb bool) bool {
	switch value {
	case "image/webp", "image/png":
		return true
	case "image/jpeg", "image/gif":
		return thumb
	case "video/webm":
		return !thumb
	default:
		return false
	}
}

var stickerSetTemplate = template.Must(template.New("sticker-set").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
  <meta name="theme-color" content="#2563eb">
  <title>{{.Title}} - {{.AppName}}</title>
  <meta name="description" content="{{.Subtitle}}">
  <link rel="canonical" href="{{.CanonicalURL}}">
  <link rel="icon" type="image/png" href="/_public/assets/logo.png">
  <meta property="og:site_name" content="{{.AppName}}">
  <meta property="og:title" content="{{.Title}}">
  <meta property="og:description" content="{{.Subtitle}}">
  <meta property="og:url" content="{{.CanonicalURL}}">
  {{if .OGImage}}<meta property="og:image" content="{{.OGImage}}">{{end}}
  <meta name="robots" content="noindex">
  <style>` + publicPageStyleSheet + `
    .kind{display:inline-block; color:var(--accent); background:color-mix(in srgb,var(--accent) 12%,transparent); font-size:12.5px; font-weight:700; letter-spacing:.3px; padding:4px 10px; border-radius:8px; margin-bottom:14px}
    main{align-items:flex-start}
    .card.set{max-width:760px; margin-top:4vh}
    .set .head{max-width:430px; margin:0 auto}
    .set .actions{margin-top:22px}
    .grid{display:grid; grid-template-columns:repeat(auto-fill,minmax(104px,1fr)); gap:6px; margin-top:28px; padding-top:24px; border-top:1px solid var(--line)}
    .grid.emoji{grid-template-columns:repeat(auto-fill,minmax(56px,1fr)); gap:4px}
    .it{position:relative; aspect-ratio:1/1; border-radius:14px; display:flex; align-items:center; justify-content:center; transition:background .16s ease}
    .it:hover{background:var(--surface-2)}
    .it .media{position:absolute; inset:8%; width:84%; height:84%; object-fit:contain; display:block}
    .emoji .it{border-radius:10px}
    .emoji .it .media{inset:10%; width:80%; height:80%}
    .it video.media{opacity:0; transition:opacity .2s ease}
    .it.playing video.media{opacity:1}
    .it.playing img.media{opacity:0}
    .it svg.media{fill:var(--line-strong)}
    .it .alt{font-size:40px; line-height:1}
    .emoji .it .alt{font-size:26px}
    .tc{filter:brightness(0) opacity(.8)}
    .more{color:var(--muted); font-weight:700; font-size:18px; background:var(--surface-2)}
    @media (prefers-color-scheme: dark){ .tc{filter:none} }
    @media (max-width:480px){
      main{padding:12px}
      .card.set{padding:26px 14px 18px; margin-top:0}
      .grid{grid-template-columns:repeat(auto-fill,minmax(76px,1fr)); gap:2px; margin-top:22px; padding-top:18px}
      .grid.emoji{grid-template-columns:repeat(auto-fill,minmax(46px,1fr))}
    }
  </style>
</head>
<body>` + publicBgOrbsMarkup + `
  <header>
    <a class="brand" href="{{.HomeURL}}" aria-label="{{.AppName}}">
      <img src="/_public/assets/logo.png" alt="{{.AppName}}">
      <span>{{.AppName}}</span>
    </a>
    <a class="btn btn-ghost" href="{{.DownloadURL}}">Download</a>
  </header>
  <main>
    <div class="card set">
      <div class="head">
        <div class="kind">{{.KindLabel}}</div>
        <h2 style="font-size:24px">{{.Title}}</h2>
        {{if .Subtitle}}<div class="sub">{{.Subtitle}}</div>{{end}}
        {{if .Description}}<div class="about">{{.Description}}</div>{{end}}
        <div class="actions"><a class="btn btn-primary" href="{{.AppURL}}">Open in {{.AppName}}</a></div>
      </div>
      {{if .Items}}<div class="grid{{if .Emoji}} emoji{{end}}">
        {{range .Items}}<div class="it"{{if .VideoURL}} data-video="{{.VideoURL}}"{{end}}{{if .Alt}} title="{{.Alt}}"{{end}}>
          {{- if .ImageURL}}<img class="media{{if .TextColor}} tc{{end}}" src="{{.ImageURL}}" alt="{{.Alt}}" loading="lazy" decoding="async">
          {{- else if .ThumbURL}}<img class="media{{if .TextColor}} tc{{end}}" src="{{.ThumbURL}}" alt="{{.Alt}}" loading="lazy" decoding="async">
          {{- else if .PathD}}<svg class="media" viewBox="0 0 512 512" aria-label="{{.Alt}}"><path d="{{.PathD}}"/></svg>
          {{- else if .Alt}}<span class="alt">{{.Alt}}</span>{{end -}}
        </div>{{end}}
        {{if .More}}<div class="it more">+{{.More}}</div>{{end}}
      </div>{{end}}
    </div>
  </main>` + publicBgIconsScript + `
  <script>
    (function(){
      var cells = document.querySelectorAll('.it[data-video]');
      if (!cells.length || !('IntersectionObserver' in window)) return;
      if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
      // WebKit (Safari, every iOS browser) draws VP9 alpha WebM on black;
      // keep the transparent thumbnails there.
      var ua = navigator.userAgent;
      if (/AppleWebKit/.test(ua) && !/Chrome|Chromium|Android|Edg\//.test(ua)) return;
      var probe = document.createElement('video');
      if (!probe.canPlayType || !probe.canPlayType('video/webm; codecs="vp9"')) return;
      var io = new IntersectionObserver(function(entries){
        entries.forEach(function(e){
          var el = e.target, v = el._v;
          if (!e.isIntersecting) { if (v) v.pause(); return; }
          if (!v) {
            v = document.createElement('video');
            v.className = 'media';
            v.muted = true; v.loop = true; v.autoplay = true; v.playsInline = true;
            v.setAttribute('muted', ''); v.setAttribute('playsinline', ''); v.setAttribute('loop', '');
            v.preload = 'auto';
            var tc = el.querySelector('img.tc'); if (tc) v.classList.add('tc');
            v.addEventListener('playing', function(){ el.classList.add('playing'); });
            v.addEventListener('error', function(){ el.classList.remove('playing'); v.remove(); });
            v.src = el.getAttribute('data-video');
            el.appendChild(v);
            el._v = v;
          }
          var p = v.play(); if (p && p.catch) p.catch(function(){});
        });
      }, { rootMargin: '150px' });
      cells.forEach(function(el){ io.observe(el); });
    })();
  </script>
</body>
</html>
`))
