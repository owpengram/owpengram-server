package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/jpeg"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"

	"telesrv/internal/domain"
)

const (
	// WallpaperMaxSide bounds the stored wallpaper: a larger image is scaled
	// down to fit, as tdesktop's PrepareWallPaper (and the web client after
	// it) prepares its uploads.
	WallpaperMaxSide = 2960
	// wallpaperMaxAspect refuses strips a chat background cannot use
	// (Ui::PreprocessBackgroundImage crops anything longer than 40:1).
	wallpaperMaxAspect = 40
	// wallpaperThumbSide is the 'm' thumbnail box, the size of the catalog
	// wallpapers' only thumbnail and what DrKLO picks for the preview cell
	// (getClosestPhotoSizeWithSize(thumbs, 320)).
	wallpaperThumbSide   = 320
	wallpaperJPEGQuality = 87
	wallpaperFileName    = "wallpaper.jpg"
	wallpaperMimeType    = "image/jpeg"
)

// CreateWallpaperDocumentFromUpload stores the file of account.uploadWallPaper
// as an image document the way Telegram returns it: image/jpeg with
// documentAttributeImageSize + documentAttributeFilename and an 'm'
// thumbnail. The upload must be a JPEG or PNG (mimeType image/jpeg or
// image/png) within the avatar source limits; PNGs and images larger than
// WallpaperMaxSide are re-encoded to JPEG, a fitting JPEG is kept as sent.
// Errors: domain.ErrWallpaperMimeInvalid, ErrWallpaperFileInvalid,
// ErrWallpaperDimensionsInvalid, the upload part errors, and
// ErrMediaContentBlocked from the upload content policy. A retried call with
// the same file returns the same document.
func (s *Service) CreateWallpaperDocumentFromUpload(ctx context.Context, file domain.UploadedFileRef, mimeType string) (domain.Document, error) {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType != "image/jpeg" && mimeType != "image/png" {
		return domain.Document{}, domain.ErrWallpaperMimeInvalid
	}
	// The intent spec only keys the upload receipt: a wallpaper materialized
	// from this file id never replays as an ordinary document or vice versa.
	intentSpec := domain.DocumentSpec{MimeType: "wallpaper/" + mimeType}
	intentHash, err := uploadedMediaIntentHash(domain.UploadedMediaDocument, file, &intentSpec)
	if err != nil {
		return domain.Document{}, err
	}
	if doc, found, err := s.replayUploadedDocument(ctx, file, intentHash); err != nil || found {
		return doc, err
	}
	size, err := s.UploadedFileSize(ctx, file)
	if err != nil {
		return domain.Document{}, err
	}
	if size <= 0 || size > avatarSourceMaxBytes {
		return domain.Document{}, domain.ErrWallpaperFileInvalid
	}
	if domain.ContentUploaderFrom(ctx) == 0 {
		ctx = domain.WithContentUploader(ctx, file.OwnerUserID)
	}
	if err := s.checkUploadContent(ctx, file, mimeType, "wallpaper"); err != nil {
		return domain.Document{}, err
	}
	data, err := s.readUploadBytes(ctx, file.OwnerUserID, file.FileID, file.Parts)
	if err != nil {
		return domain.Document{}, err
	}
	data = s.sanitizeImageBytes(ctx, data, file.OwnerUserID, "wallpaper")
	prepared, err := prepareWallpaperImage(data)
	if err != nil {
		return domain.Document{}, err
	}
	doc, err := s.storeWallpaperDocument(ctx, prepared, file.OwnerUserID)
	if err != nil {
		return domain.Document{}, err
	}
	receipt, err := s.commitUploadedMediaReceipt(ctx, file, domain.UploadedMediaDocument, intentHash, doc.ID)
	if err != nil {
		return domain.Document{}, err
	}
	if receipt.MediaID != doc.ID {
		winner, found, err := s.media.GetDocument(ctx, receipt.MediaID)
		if err != nil {
			return domain.Document{}, err
		}
		if !found {
			return domain.Document{}, fmt.Errorf("concurrent wallpaper upload receipt references missing document %d", receipt.MediaID)
		}
		doc = winner
	}
	s.cleanupMaterializedUpload(ctx, file, "wallpaper materialized")
	return doc, nil
}

// storeWallpaperDocument stores a prepared wallpaper (image as doc:<id>, its
// thumbnail as doc:<id>:m) and its document row.
func (s *Service) storeWallpaperDocument(ctx context.Context, prepared preparedWallpaper, ownerUserID int64) (domain.Document, error) {
	if allowed, err := s.spaceGuard.Allow(int64(len(prepared.image) + len(prepared.thumb))); err != nil {
		return domain.Document{}, err
	} else if !allowed {
		return domain.Document{}, domain.ErrStorageFull
	}

	docID := randomID()
	imageKey, err := s.blobs.Put(ctx, prepared.image)
	if err != nil {
		return domain.Document{}, err
	}
	imageSum := sha256.Sum256(prepared.image)
	imageBlob := domain.FileBlob{
		LocationKey: fmt.Sprintf("doc:%d", docID),
		Backend:     domain.MediaBackend(s.blobs.Name()),
		ObjectKey:   imageKey,
		Size:        int64(len(prepared.image)),
		SHA256:      append([]byte(nil), imageSum[:]...),
		MimeType:    wallpaperMimeType,
	}
	if err := s.media.PutFileBlob(ctx, imageBlob); err != nil {
		return domain.Document{}, err
	}
	s.blobCache.put(imageBlob.LocationKey, imageBlob)

	thumbKey, err := s.blobs.Put(ctx, prepared.thumb)
	if err != nil {
		return domain.Document{}, err
	}
	thumbBlob := domain.FileBlob{
		LocationKey: fmt.Sprintf("doc:%d:m", docID),
		Backend:     domain.MediaBackend(s.blobs.Name()),
		ObjectKey:   thumbKey,
		Size:        int64(len(prepared.thumb)),
		MimeType:    wallpaperMimeType,
	}
	if err := s.media.PutFileBlob(ctx, thumbBlob); err != nil {
		return domain.Document{}, err
	}
	s.blobCache.put(thumbBlob.LocationKey, thumbBlob)
	s.prewarmSmallBlob(thumbKey, prepared.thumb)

	doc := domain.Document{
		ID:            docID,
		AccessHash:    randomID(),
		FileReference: randomFileReference(),
		Date:          int(time.Now().Unix()),
		MimeType:      wallpaperMimeType,
		Size:          int64(len(prepared.image)),
		DCID:          s.dc,
		Attributes: []domain.DocumentAttribute{
			{Kind: domain.DocAttrImageSize, W: prepared.width, H: prepared.height},
			{Kind: domain.DocAttrFilename, FileName: wallpaperFileName},
		},
		Thumbs: []domain.PhotoSize{{
			Kind: domain.PhotoSizeKindDefault,
			Type: "m",
			W:    prepared.thumbWidth,
			H:    prepared.thumbHeight,
			Size: len(prepared.thumb),
		}},
		OwnerUserID: ownerUserID,
	}
	if err := s.media.PutDocument(ctx, doc); err != nil {
		return domain.Document{}, err
	}
	return doc, nil
}

// AdminCreateWallpaperDocument stores an image the operator uploaded for the
// server's wallpaper gallery (admin panel) exactly like an
// account.uploadWallPaper image: JPEG or PNG within the same limits (10 MiB,
// 25 MP, at most 40:1), re-encoded to JPEG when it is a PNG or larger than
// WallpaperMaxSide, with an 'm' thumbnail. Bytes after the image's end are
// dropped. The document has no owner.
func (s *Service) AdminCreateWallpaperDocument(ctx context.Context, data []byte) (domain.Document, error) {
	if len(data) == 0 || int64(len(data)) > avatarSourceMaxBytes {
		return domain.Document{}, domain.ErrWallpaperFileInvalid
	}
	if end := imageEnd(data); end > 0 && end < int64(len(data)) {
		data = data[:end]
	}
	prepared, err := prepareWallpaperImage(data)
	if err != nil {
		return domain.Document{}, err
	}
	return s.storeWallpaperDocument(ctx, prepared, 0)
}

// AdminWallpaperUploadMaxBytes is the largest image the gallery accepts,
// the account.uploadWallPaper limit.
const AdminWallpaperUploadMaxBytes = avatarSourceMaxBytes

type preparedWallpaper struct {
	image                   []byte
	width, height           int
	thumb                   []byte
	thumbWidth, thumbHeight int
}

// prepareWallpaperImage validates an uploaded wallpaper and renders the
// stored JPEG and its 'm' thumbnail. Transparent PNG pixels are flattened
// onto white: a JPEG has no alpha and a chat background is opaque.
func prepareWallpaperImage(data []byte) (preparedWallpaper, error) {
	if len(data) == 0 || int64(len(data)) > avatarSourceMaxBytes {
		return preparedWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 {
		return preparedWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	width, height := cfg.Width, cfg.Height
	if int64(width)*int64(height) > avatarSourceMaxPixels ||
		width > wallpaperMaxAspect*height || height > wallpaperMaxAspect*width {
		return preparedWallpaper{}, domain.ErrWallpaperDimensionsInvalid
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return preparedWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	bounds := src.Bounds()
	if bounds.Dx() != width || bounds.Dy() != height {
		return preparedWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	out := preparedWallpaper{}
	out.width, out.height = scaleDown(width, height, WallpaperMaxSide)
	out.width, out.height = maxInt(1, out.width), maxInt(1, out.height)
	if format == "jpeg" && out.width == width && out.height == height {
		out.image = data
	} else if out.image, err = renderWallpaperJPEG(src, out.width, out.height); err != nil {
		return preparedWallpaper{}, err
	}
	out.thumbWidth, out.thumbHeight = scaleDown(width, height, wallpaperThumbSide)
	out.thumbWidth, out.thumbHeight = maxInt(1, out.thumbWidth), maxInt(1, out.thumbHeight)
	if out.thumb, err = renderWallpaperJPEG(src, out.thumbWidth, out.thumbHeight); err != nil {
		return preparedWallpaper{}, err
	}
	return out, nil
}

// renderWallpaperJPEG scales src into a width x height opaque JPEG.
func renderWallpaperJPEG(src image.Image, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, errors.New("wallpaper rendition without size")
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	stddraw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	if src.Bounds().Dx() == width && src.Bounds().Dy() == height {
		stddraw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, stddraw.Over)
	} else {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: wallpaperJPEGQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
