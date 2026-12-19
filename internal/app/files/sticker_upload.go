package files

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"image"
	_ "image/png" // static sticker uploads
	"io"

	_ "golang.org/x/image/webp" // static sticker uploads

	"telesrv/internal/domain"
)

// Bot API wave 3 "stickers": the sticker files a bot sends (uploadStickerFile,
// InputSticker.sticker, setStickerSetThumbnail) are checked against
// Telegram's requirements (core.telegram.org/stickers) and stored as loose
// documents that createNewStickerSet / addStickerToSet then attach to a set:
//   - static: PNG or WebP, one side exactly 512 px and the other at most 512
//     (custom emoji 100x100), at most 512 KB; a PNG is stored as lossless WebP
//   - animated: TGS (gzipped Lottie), 512x512 canvas (custom emoji 100x100),
//     at most 3 seconds and 60 fps, at most 64 KB
//   - video: WebM with VP9 video and no audio, the same sizes, at most
//     3 seconds and 256 KB
// A set thumbnail is 100x100: an image of at most 128 KB, a TGS or a WebM of
// at most 32 KB.

const pngMagic = "\x89PNG\r\n\x1a\n"

// PrepareStickerFile checks a sticker file and stores it as a document. An
// existing sticker (a file_id of a sticker already in a set) is returned as
// it is; the set it is added to gets its own copy.
func (s *Service) PrepareStickerFile(ctx context.Context, in domain.StickerFileInput) (domain.Document, error) {
	data := in.Data
	if in.DocumentID != 0 {
		docs, err := s.media.GetDocuments(ctx, []int64{in.DocumentID})
		if err != nil {
			return domain.Document{}, err
		}
		if len(docs) != 1 || docs[0].ID != in.DocumentID {
			return domain.Document{}, domain.ErrStickerSetFileInvalid
		}
		doc := docs[0]
		if doc.IsStickerLike() && !in.Thumbnail {
			if stickerDocumentFormat(doc) != in.Format {
				return domain.Document{}, stickerFormatError(in.Format, in.Thumbnail)
			}
			return doc, nil
		}
		raw, ok := s.readStickerMaterialBlob(ctx, doc)
		if !ok {
			return domain.Document{}, stickerFormatError(in.Format, in.Thumbnail)
		}
		data = raw
	}
	if len(data) == 0 {
		return domain.Document{}, domain.ErrStickerSetFileInvalid
	}
	var (
		mimeType string
		fileName string
		attrs    []domain.DocumentAttribute
		err      error
	)
	switch in.Format {
	case domain.StickerFormatStatic:
		var w, h int
		data, w, h, err = prepareStaticStickerFile(data, in)
		mimeType, fileName = stickerMaterialMimeWebP, "sticker.webp"
		attrs = []domain.DocumentAttribute{{Kind: domain.DocAttrImageSize, W: w, H: h}}
	case domain.StickerFormatAnimated:
		var w, h int
		w, h, err = checkAnimatedStickerFile(data, in)
		mimeType, fileName = stickerMaterialMimeTGS, "sticker.tgs"
		attrs = []domain.DocumentAttribute{{Kind: domain.DocAttrImageSize, W: w, H: h}}
	case domain.StickerFormatVideo:
		var info webmInfo
		info, err = checkVideoStickerFile(data, in)
		mimeType, fileName = stickerMaterialMimeWebM, "sticker.webm"
		attrs = []domain.DocumentAttribute{{
			Kind: domain.DocAttrVideo, W: info.width, H: info.height, Duration: info.duration, NoSound: true,
		}}
	default:
		return domain.Document{}, domain.ErrStickerSetFileInvalid
	}
	if err != nil {
		return domain.Document{}, err
	}
	attrs = append([]domain.DocumentAttribute{{Kind: domain.DocAttrFilename, FileName: fileName}}, attrs...)
	return s.CreateDocumentFromBytes(ctx, data, domain.DocumentSpec{
		MimeType: mimeType, Attributes: attrs, ForceFile: true,
	})
}

// stickerDocumentFormat is the Bot API format of a sticker document.
func stickerDocumentFormat(doc domain.Document) string {
	switch canonicalStickerMaterialMime(doc.StickerSetMaterialMime()) {
	case stickerMaterialMimeTGS, stickerMaterialMimeJSON:
		return domain.StickerFormatAnimated
	case stickerMaterialMimeWebM, stickerMaterialMimeMP4:
		return domain.StickerFormatVideo
	default:
		return domain.StickerFormatStatic
	}
}

func stickerFormatError(format string, thumbnail bool) error {
	switch {
	case thumbnail && format == domain.StickerFormatAnimated:
		return domain.ErrStickerThumbTGSInvalid
	case thumbnail:
		return domain.ErrStickerThumbInvalid
	case format == domain.StickerFormatAnimated:
		return domain.ErrStickerTGSNoTGS
	case format == domain.StickerFormatVideo:
		return domain.ErrStickerVideoNoWebM
	default:
		return domain.ErrStickerPNGNoPNG
	}
}

// stickerSidesValid: a thumbnail and a custom emoji are exactly 100x100, a
// sticker has one side of exactly 512 px and the other at most 512.
func stickerSidesValid(w, h int, in domain.StickerFileInput) bool {
	if in.Thumbnail || in.StickerType == domain.StickerTypeCustomEmoji {
		return w == domain.CustomEmojiStickerSide && h == domain.CustomEmojiStickerSide
	}
	side := domain.StickerCanvasSide
	return w > 0 && h > 0 && w <= side && h <= side && (w == side || h == side)
}

func prepareStaticStickerFile(data []byte, in domain.StickerFileInput) ([]byte, int, int, error) {
	isPNG := bytes.HasPrefix(data, []byte(pngMagic))
	if !isPNG && !isWebPData(data) {
		return nil, 0, 0, stickerFormatError(domain.StickerFormatStatic, in.Thumbnail)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, stickerFormatError(domain.StickerFormatStatic, in.Thumbnail)
	}
	if !stickerSidesValid(cfg.Width, cfg.Height, in) {
		if in.Thumbnail {
			return nil, 0, 0, domain.ErrStickerThumbInvalid
		}
		return nil, 0, 0, domain.ErrStickerPNGDimensions
	}
	if isPNG {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, 0, 0, stickerFormatError(domain.StickerFormatStatic, in.Thumbnail)
		}
		data, err = encodeLosslessWebP(img)
		if err != nil {
			return nil, 0, 0, stickerFormatError(domain.StickerFormatStatic, in.Thumbnail)
		}
	}
	limit := domain.MaxStaticStickerFileSize
	if in.Thumbnail {
		limit = domain.MaxStaticStickerThumbFileSize
	}
	if len(data) > limit {
		if in.Thumbnail {
			return nil, 0, 0, domain.ErrStickerThumbInvalid
		}
		return nil, 0, 0, domain.ErrStickerFileTooBig
	}
	return data, cfg.Width, cfg.Height, nil
}

func checkAnimatedStickerFile(data []byte, in domain.StickerFileInput) (int, int, error) {
	bad := stickerFormatError(domain.StickerFormatAnimated, in.Thumbnail)
	limit := domain.MaxAnimatedStickerFileSize
	if in.Thumbnail {
		limit = domain.MaxAnimatedStickerThumbFileSize
	}
	if len(data) > limit {
		if in.Thumbnail {
			return 0, 0, bad
		}
		return 0, 0, domain.ErrStickerFileTooBig
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return 0, 0, bad
	}
	defer gz.Close()
	lottie, err := io.ReadAll(io.LimitReader(gz, domain.MaxStickerMaterialDocumentSize+1))
	if err != nil || int64(len(lottie)) > domain.MaxStickerMaterialDocumentSize {
		return 0, 0, bad
	}
	var root struct {
		Version   string  `json:"v"`
		W         int     `json:"w"`
		H         int     `json:"h"`
		FrameRate float64 `json:"fr"`
		InPoint   float64 `json:"ip"`
		OutPoint  float64 `json:"op"`
	}
	if err := json.Unmarshal(normalizeLottieStickerJSON(lottie), &root); err != nil || root.Version == "" {
		return 0, 0, bad
	}
	want := domain.StickerCanvasSide
	if in.Thumbnail || in.StickerType == domain.StickerTypeCustomEmoji {
		want = domain.CustomEmojiStickerSide
	}
	if root.W != want || root.H != want {
		return 0, 0, bad
	}
	if root.FrameRate <= 0 || root.FrameRate > 60 || root.OutPoint <= root.InPoint ||
		(root.OutPoint-root.InPoint)/root.FrameRate > domain.MaxStickerDurationSeconds+0.01 {
		return 0, 0, bad
	}
	return root.W, root.H, nil
}

func checkVideoStickerFile(data []byte, in domain.StickerFileInput) (webmInfo, error) {
	bad := stickerFormatError(domain.StickerFormatVideo, in.Thumbnail)
	limit := domain.MaxVideoStickerFileSize
	if in.Thumbnail {
		limit = domain.MaxAnimatedStickerThumbFileSize
	}
	if len(data) > limit {
		if in.Thumbnail {
			return webmInfo{}, bad
		}
		return webmInfo{}, domain.ErrStickerVideoBig
	}
	info, ok := probeWebM(data)
	if !ok || info.docType != "webm" || !info.hasVideo || info.hasAudio || info.codec != "V_VP9" {
		return webmInfo{}, bad
	}
	if !stickerSidesValid(info.width, info.height, in) {
		return webmInfo{}, bad
	}
	if info.duration > domain.MaxStickerDurationSeconds+0.05 {
		if in.Thumbnail {
			return webmInfo{}, bad
		}
		return webmInfo{}, domain.ErrStickerVideoLong
	}
	return info, nil
}
