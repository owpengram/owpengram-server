package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // image.DecodeConfig of uploaded wallpapers
	_ "image/png"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
	"telesrv/internal/seed/appearance"
)

const (
	ActionCreateGalleryWallpaper    = "wallpaper_gallery.create"
	ActionSetGalleryWallpaperHidden = "wallpaper_gallery.set_hidden"
	ActionEditGalleryWallpaper      = "wallpaper_gallery.edit"
	ActionDeleteGalleryWallpaper    = "wallpaper_gallery.delete"
	ActionReorderGalleryWallpapers  = "wallpaper_gallery.reorder"
	ActionResetWallpaperGallery     = "wallpaper_gallery.reset"
)

// MaxGalleryWallpaperUploadBytes matches account.uploadWallPaper's limit
// (files.AdminWallpaperUploadMaxBytes).
const MaxGalleryWallpaperUploadBytes = 10 << 20

// maxGalleryThumbBytes bounds a preview read: 'm' thumbnails are a few KB.
const maxGalleryThumbBytes = 2 << 20

// WallpaperGalleryService is the operator-facing side of the server's
// wallpaper gallery (app/wallpapers.Gallery).
type WallpaperGalleryService interface {
	AdminList(ctx context.Context) (customized bool, list []domain.GalleryWallpaper, err error)
	AddImage(ctx context.Context, doc domain.Document, edit domain.GalleryWallpaperEdit) (domain.GalleryWallpaper, error)
	AddFill(ctx context.Context, edit domain.GalleryWallpaperEdit) (domain.GalleryWallpaper, error)
	SetHidden(ctx context.Context, id int64, hidden bool) error
	Edit(ctx context.Context, id int64, edit domain.GalleryWallpaperEdit) error
	Delete(ctx context.Context, id int64) error
	Reorder(ctx context.Context, ids []int64) error
	Reset(ctx context.Context) error
}

// WallpaperDocumentService stores an image uploaded for the gallery
// (files.Service.AdminCreateWallpaperDocument).
type WallpaperDocumentService interface {
	AdminCreateWallpaperDocument(ctx context.Context, data []byte) (domain.Document, error)
}

// WallpaperLook is the editable look of a gallery wallpaper as the admin
// panel sends and shows it: the dark flag and the wallPaperSettings clients
// render it with. Colors holds 0-4 RGB values (24 bit); Intensity (-100..100)
// applies to pattern wallpapers, Rotation (0..315, steps of 45) to
// gradients, Blur and Motion to images.
type WallpaperLook struct {
	Dark      bool  `json:"dark"`
	Colors    []int `json:"colors,omitempty"`
	Intensity *int  `json:"intensity,omitempty"`
	Rotation  *int  `json:"rotation,omitempty"`
	Blur      bool  `json:"blur,omitempty"`
	Motion    bool  `json:"motion,omitempty"`
}

// Edit converts the look into the gallery's form.
func (l WallpaperLook) Edit() (domain.GalleryWallpaperEdit, error) {
	if len(l.Colors) > 4 {
		return domain.GalleryWallpaperEdit{}, fmt.Errorf("%w: at most 4 colours", domain.ErrGalleryWallpaperInvalid)
	}
	s := domain.WallpaperSettings{Blur: l.Blur, Motion: l.Motion}
	for i, c := range l.Colors {
		switch i {
		case 0:
			s.HasBackgroundColor, s.BackgroundColor = true, c
		case 1:
			s.HasSecondBackgroundColor, s.SecondBackgroundColor = true, c
		case 2:
			s.HasThirdBackgroundColor, s.ThirdBackgroundColor = true, c
		case 3:
			s.HasFourthBackgroundColor, s.FourthBackgroundColor = true, c
		}
	}
	if l.Intensity != nil {
		s.HasIntensity, s.Intensity = true, *l.Intensity
	}
	if l.Rotation != nil && *l.Rotation != 0 {
		s.HasRotation, s.Rotation = true, *l.Rotation
	}
	return domain.GalleryWallpaperEdit{Dark: l.Dark, Settings: s}, nil
}

func lookOf(wp domain.GalleryWallpaper) WallpaperLook {
	s := wp.Settings
	out := WallpaperLook{Dark: wp.Dark, Blur: s.Blur, Motion: s.Motion}
	for _, c := range []struct {
		has bool
		v   int
	}{
		{s.HasBackgroundColor, s.BackgroundColor},
		{s.HasSecondBackgroundColor, s.SecondBackgroundColor},
		{s.HasThirdBackgroundColor, s.ThirdBackgroundColor},
		{s.HasFourthBackgroundColor, s.FourthBackgroundColor},
	} {
		if !c.has {
			break
		}
		out.Colors = append(out.Colors, c.v)
	}
	if s.HasIntensity {
		v := s.Intensity
		out.Intensity = &v
	}
	if s.HasRotation {
		v := s.Rotation
		out.Rotation = &v
	}
	return out
}

// GalleryWallpaperView is one wallpaper on the admin page.
type GalleryWallpaperView struct {
	ID         string        `json:"id"`
	Slug       string        `json:"slug,omitempty"`
	Kind       string        `json:"kind"`
	Default    bool          `json:"default"`
	Pattern    bool          `json:"pattern"`
	Hidden     bool          `json:"hidden"`
	Position   int           `json:"position"`
	DocumentID string        `json:"document_id,omitempty"`
	MimeType   string        `json:"mime_type,omitempty"`
	Width      int           `json:"width,omitempty"`
	Height     int           `json:"height,omitempty"`
	Size       int64         `json:"size,omitempty"`
	HasThumb   bool          `json:"has_thumb"`
	Look       WallpaperLook `json:"look"`
	CreatedAt  int64         `json:"created_at,omitempty"`
}

// WallpaperGalleryView is the admin page's data. Customized=false means
// the server shows the embedded default set.
type WallpaperGalleryView struct {
	Customized     bool                   `json:"customized"`
	Wallpapers     []GalleryWallpaperView `json:"wallpapers"`
	Max            int                    `json:"max"`
	MaxUploadBytes int                    `json:"max_upload_bytes"`
}

// galleryDocument is what the page needs to know about a wallpaper's file.
type galleryDocument struct {
	id                  int64
	mime                string
	width, height       int
	size                int64
	thumbPath           string // embedded seed thumbnail
	hasThumb            bool
	thumbLocationSuffix string
}

func galleryDocumentOf(wp domain.GalleryWallpaper) (galleryDocument, bool) {
	switch wp.Kind {
	case domain.GalleryWallpaperImage:
		if wp.Document == nil || wp.Document.ID == 0 {
			return galleryDocument{}, false
		}
		out := galleryDocument{id: wp.Document.ID, mime: wp.Document.MimeType, size: wp.Document.Size}
		for _, attr := range wp.Document.Attributes {
			if attr.Kind == domain.DocAttrImageSize {
				out.width, out.height = attr.W, attr.H
			}
		}
		for _, thumb := range wp.Document.Thumbs {
			if thumb.Type != "" {
				out.hasThumb, out.thumbLocationSuffix = true, thumb.Type
				break
			}
		}
		return out, true
	case domain.GalleryWallpaperSeed:
		var entry appearance.Wallpaper
		if err := json.Unmarshal(wp.SeedData, &entry); err != nil || entry.Document.ID == 0 {
			return galleryDocument{}, false
		}
		out := galleryDocument{id: entry.Document.ID, mime: entry.Document.MimeType, size: entry.Document.Size}
		for _, attr := range entry.Document.Attributes {
			if attr.Kind == "image_size" {
				out.width, out.height = attr.W, attr.H
			}
		}
		for _, thumb := range entry.Document.Thumbs {
			if thumb.Type != "" {
				out.hasThumb, out.thumbLocationSuffix, out.thumbPath = true, thumb.Type, thumb.Path
				break
			}
		}
		return out, true
	default:
		return galleryDocument{}, false
	}
}

func galleryWallpaperView(wp domain.GalleryWallpaper) GalleryWallpaperView {
	out := GalleryWallpaperView{
		ID:        strconv.FormatInt(wp.ID, 10),
		Slug:      wp.Slug,
		Kind:      string(wp.Kind),
		Default:   wp.Kind == domain.GalleryWallpaperSeed,
		Pattern:   wp.Pattern,
		Hidden:    wp.Hidden,
		Position:  wp.Position,
		Look:      lookOf(wp),
		CreatedAt: wp.CreatedAt,
	}
	if doc, ok := galleryDocumentOf(wp); ok {
		out.DocumentID = strconv.FormatInt(doc.id, 10)
		out.MimeType, out.Width, out.Height, out.Size = doc.mime, doc.width, doc.height, doc.size
		out.HasThumb = doc.hasThumb
	}
	return out
}

// WallpaperGallery returns the admin page's view of the gallery.
func (s *Service) WallpaperGallery(ctx context.Context) (WallpaperGalleryView, error) {
	if s == nil || s.wallpapers == nil {
		return WallpaperGalleryView{}, domain.ErrGalleryWallpaperUnavailable
	}
	customized, list, err := s.wallpapers.AdminList(ctx)
	if err != nil {
		return WallpaperGalleryView{}, err
	}
	out := WallpaperGalleryView{
		Customized:     customized,
		Wallpapers:     make([]GalleryWallpaperView, 0, len(list)),
		Max:            domain.MaxGalleryWallpapers,
		MaxUploadBytes: MaxGalleryWallpaperUploadBytes,
	}
	for _, wp := range list {
		out.Wallpapers = append(out.Wallpapers, galleryWallpaperView(wp))
	}
	return out, nil
}

// WallpaperGalleryThumb returns a gallery wallpaper's preview thumbnail
// (JPEG or PNG). Pattern thumbnails are transparent PNGs the page draws on
// the wallpaper's colours.
func (s *Service) WallpaperGalleryThumb(ctx context.Context, id int64) ([]byte, string, bool, error) {
	if s == nil || s.wallpapers == nil || id == 0 {
		return nil, "", false, nil
	}
	_, list, err := s.wallpapers.AdminList(ctx)
	if err != nil {
		return nil, "", false, err
	}
	var doc galleryDocument
	found := false
	for _, wp := range list {
		if wp.ID == id {
			doc, found = galleryDocumentOf(wp)
			break
		}
	}
	if !found || !doc.hasThumb {
		return nil, "", false, nil
	}
	var data []byte
	if s.photos != nil {
		chunk, ok, err := s.photos.GetFile(ctx, domain.FileDownloadRequest{
			LocationKey: fmt.Sprintf("doc:%d:%s", doc.id, doc.thumbLocationSuffix),
			Limit:       maxGalleryThumbBytes + 1,
		})
		if err != nil {
			return nil, "", false, err
		}
		if ok && chunk.Total > 0 && chunk.Total <= maxGalleryThumbBytes && int64(len(chunk.Bytes)) == chunk.Total {
			data = chunk.Bytes
		}
	}
	if data == nil && doc.thumbPath != "" {
		// A default whose blobs are not in media storage (yet): read the
		// embedded copy.
		if raw, err := appearance.FS.ReadFile(doc.thumbPath); err == nil && len(raw) <= maxGalleryThumbBytes {
			data = raw
		}
	}
	if data == nil {
		return nil, "", false, nil
	}
	contentType := http.DetectContentType(data)
	if contentType != "image/jpeg" && contentType != "image/png" {
		return nil, "", false, nil
	}
	return data, contentType, true, nil
}

// CreateGalleryWallpaperRequest adds a wallpaper to the gallery: Kind
// "image" with an uploaded JPEG/PNG (Data), or "fill" (colours only).
type CreateGalleryWallpaperRequest struct {
	CommandMeta
	Kind          string        `json:"kind"`
	Look          WallpaperLook `json:"look"`
	FileName      string        `json:"file_name,omitempty"`
	Data          []byte        `json:"-"`
	ContentSHA256 string        `json:"content_sha256,omitempty"`
}

// SetGalleryWallpaperHiddenRequest hides or shows a wallpaper.
type SetGalleryWallpaperHiddenRequest struct {
	CommandMeta
	ID     int64 `json:"id"`
	Hidden bool  `json:"hidden"`
}

// EditGalleryWallpaperRequest changes a wallpaper's look.
type EditGalleryWallpaperRequest struct {
	CommandMeta
	ID   int64         `json:"id"`
	Look WallpaperLook `json:"look"`
}

// DeleteGalleryWallpaperRequest soft-deletes a wallpaper.
type DeleteGalleryWallpaperRequest struct {
	CommandMeta
	ID int64 `json:"id"`
}

// ReorderGalleryWallpapersRequest sets the order: IDs lists every wallpaper
// on the page (hidden ones included) once.
type ReorderGalleryWallpapersRequest struct {
	CommandMeta
	IDs []int64 `json:"ids"`
}

// ResetWallpaperGalleryRequest returns the gallery to the embedded defaults.
type ResetWallpaperGalleryRequest struct {
	CommandMeta
}

// validateGalleryImage is the dry-run check of an upload: a decodable JPEG
// or PNG within the size limit. The full checks (pixels, aspect) run when
// the files service stores it.
func validateGalleryImage(data []byte) (string, int, int, error) {
	if len(data) == 0 || len(data) > MaxGalleryWallpaperUploadBytes {
		return "", 0, 0, fmt.Errorf("%w: the image must be a JPEG or PNG of at most %d MB", domain.ErrWallpaperFileInvalid, MaxGalleryWallpaperUploadBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return "", 0, 0, fmt.Errorf("%w: the image must be a JPEG or PNG", domain.ErrWallpaperFileInvalid)
	}
	return format, cfg.Width, cfg.Height, nil
}

func (s *Service) CreateGalleryWallpaper(ctx context.Context, req CreateGalleryWallpaperRequest) (CommandResult, error) {
	if s == nil || s.wallpapers == nil {
		return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
	}
	kind := domain.GalleryWallpaperKind(strings.TrimSpace(req.Kind))
	edit, err := req.Look.Edit()
	if err != nil {
		return CommandResult{}, err
	}
	details := map[string]any{"kind": string(kind)}
	switch kind {
	case domain.GalleryWallpaperImage:
		if s.wallpaperFiles == nil {
			return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
		}
		format, w, h, err := validateGalleryImage(req.Data)
		if err != nil {
			return CommandResult{}, err
		}
		digest := sha256.Sum256(req.Data)
		req.ContentSHA256 = hex.EncodeToString(digest[:])
		details["file_name"], details["format"], details["width"], details["height"], details["bytes"] = req.FileName, format, w, h, len(req.Data)
	case domain.GalleryWallpaperFill:
		req.Data = nil
	default:
		return CommandResult{}, fmt.Errorf("%w: kind must be image or fill", domain.ErrGalleryWallpaperInvalid)
	}
	return s.runCommand(ctx, req.CommandMeta, ActionCreateGalleryWallpaper, 0, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			return CommandResult{Message: "wallpaper validated", Details: details}, nil
		}
		var (
			created domain.GalleryWallpaper
			err     error
		)
		if kind == domain.GalleryWallpaperImage {
			doc, docErr := s.wallpaperFiles.AdminCreateWallpaperDocument(ctx, req.Data)
			if docErr != nil {
				return CommandResult{Details: details}, galleryUploadError(docErr)
			}
			details["document_id"] = strconv.FormatInt(doc.ID, 10)
			created, err = s.wallpapers.AddImage(ctx, doc, edit)
		} else {
			created, err = s.wallpapers.AddFill(ctx, edit)
		}
		if err != nil {
			return CommandResult{Details: details}, err
		}
		details["id"] = strconv.FormatInt(created.ID, 10)
		return CommandResult{Message: "wallpaper added to the gallery", Details: details}, nil
	})
}

func galleryUploadError(err error) error {
	switch {
	case errors.Is(err, domain.ErrWallpaperDimensionsInvalid):
		return fmt.Errorf("%w: the image is larger than 25 megapixels or longer than 40:1", err)
	case errors.Is(err, domain.ErrWallpaperFileInvalid):
		return fmt.Errorf("%w: the file is not a usable JPEG or PNG", err)
	default:
		return err
	}
}

func (s *Service) SetGalleryWallpaperHidden(ctx context.Context, req SetGalleryWallpaperHiddenRequest) (CommandResult, error) {
	if s == nil || s.wallpapers == nil {
		return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
	}
	if req.ID == 0 {
		return CommandResult{}, domain.ErrGalleryWallpaperInvalid
	}
	return s.runCommand(ctx, req.CommandMeta, ActionSetGalleryWallpaperHidden, 0, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{"id": strconv.FormatInt(req.ID, 10), "hidden": req.Hidden}
		if req.DryRun {
			return CommandResult{Message: "visibility change validated", Details: details}, nil
		}
		if err := s.wallpapers.SetHidden(ctx, req.ID, req.Hidden); err != nil {
			return CommandResult{Details: details}, err
		}
		if req.Hidden {
			return CommandResult{Message: "wallpaper hidden", Details: details}, nil
		}
		return CommandResult{Message: "wallpaper shown", Details: details}, nil
	})
}

func (s *Service) EditGalleryWallpaper(ctx context.Context, req EditGalleryWallpaperRequest) (CommandResult, error) {
	if s == nil || s.wallpapers == nil {
		return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
	}
	if req.ID == 0 {
		return CommandResult{}, domain.ErrGalleryWallpaperInvalid
	}
	edit, err := req.Look.Edit()
	if err != nil {
		return CommandResult{}, err
	}
	return s.runCommand(ctx, req.CommandMeta, ActionEditGalleryWallpaper, 0, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{"id": strconv.FormatInt(req.ID, 10)}
		if req.DryRun {
			return CommandResult{Message: "wallpaper change validated", Details: details}, nil
		}
		if err := s.wallpapers.Edit(ctx, req.ID, edit); err != nil {
			return CommandResult{Details: details}, err
		}
		return CommandResult{Message: "wallpaper updated", Details: details}, nil
	})
}

func (s *Service) DeleteGalleryWallpaper(ctx context.Context, req DeleteGalleryWallpaperRequest) (CommandResult, error) {
	if s == nil || s.wallpapers == nil {
		return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
	}
	if req.ID == 0 {
		return CommandResult{}, domain.ErrGalleryWallpaperInvalid
	}
	return s.runCommand(ctx, req.CommandMeta, ActionDeleteGalleryWallpaper, 0, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{"id": strconv.FormatInt(req.ID, 10)}
		if req.DryRun {
			return CommandResult{Message: "wallpaper deletion validated (users who installed it keep it)", Details: details}, nil
		}
		if err := s.wallpapers.Delete(ctx, req.ID); err != nil {
			return CommandResult{Details: details}, err
		}
		return CommandResult{Message: "wallpaper removed from the gallery (users who installed it keep it)", Details: details}, nil
	})
}

func (s *Service) ReorderGalleryWallpapers(ctx context.Context, req ReorderGalleryWallpapersRequest) (CommandResult, error) {
	if s == nil || s.wallpapers == nil {
		return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
	}
	if len(req.IDs) == 0 || len(req.IDs) > domain.MaxGalleryWallpapers*4 {
		return CommandResult{}, domain.ErrGalleryWallpaperInvalid
	}
	return s.runCommand(ctx, req.CommandMeta, ActionReorderGalleryWallpapers, 0, domain.Peer{}, req, func() (CommandResult, error) {
		details := map[string]any{"count": len(req.IDs)}
		if req.DryRun {
			return CommandResult{Message: "order validated", Details: details}, nil
		}
		if err := s.wallpapers.Reorder(ctx, req.IDs); err != nil {
			return CommandResult{Details: details}, err
		}
		return CommandResult{Message: "gallery order saved", Details: details}, nil
	})
}

func (s *Service) ResetWallpaperGallery(ctx context.Context, req ResetWallpaperGalleryRequest) (CommandResult, error) {
	if s == nil || s.wallpapers == nil {
		return CommandResult{}, domain.ErrGalleryWallpaperUnavailable
	}
	return s.runCommand(ctx, req.CommandMeta, ActionResetWallpaperGallery, 0, domain.Peer{}, req, func() (CommandResult, error) {
		if req.DryRun {
			return CommandResult{Message: "reset validated: the gallery would show the built-in default set; your own wallpapers would leave it (users who installed them keep them)"}, nil
		}
		if err := s.wallpapers.Reset(ctx); err != nil {
			return CommandResult{}, err
		}
		return CommandResult{Message: "gallery reset to the built-in defaults"}, nil
	})
}
