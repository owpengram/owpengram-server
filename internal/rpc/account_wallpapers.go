package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Wallpapers come from two places: the catalog -- the server's gallery
// (r.deps.WallpaperGallery, see wallpaper_gallery.go) over the embedded seed
// catalog (compat/tdesktop) -- and wallpapers users uploaded with
// account.uploadWallPaper (r.deps.UserWallpapers). Every lookup tries the
// catalog first. A user-uploaded wallpaper is reachable by whoever holds its
// (id, access_hash) pair or its slug, as on Telegram: the pair reaches a chat
// peer inside messageActionSetChatWallPaper and the slug is the t.me/bg link.

// onAccountUploadWallPaper stores an uploaded JPEG/PNG as a new wallpaper and
// returns it with its image document. Without for_chat it also goes to the
// top of the caller's account.getWallPapers list; with for_chat (uploaded for
// messages.setChatWallPaper) it does not.
func (r *Router) onAccountUploadWallPaper(ctx context.Context, req *tg.AccountUploadWallPaperRequest) (tg.WallPaperClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if userID == 0 {
		return nil, authKeyUnregisteredErr()
	}
	files, ok := r.deps.Files.(WallpaperFilesService)
	if r.deps.Files == nil || !ok || r.deps.UserWallpapers == nil {
		return nil, notImplementedErr()
	}
	if req == nil || req.File == nil {
		return nil, tgerr400("WALLPAPER_FILE_INVALID")
	}
	switch strings.ToLower(strings.TrimSpace(req.MimeType)) {
	case "image/jpeg", "image/png":
	default:
		return nil, tgerr400("WALLPAPER_MIME_INVALID")
	}
	ref, ok := uploadedFileRef(userID, req.File)
	if !ok {
		return nil, tgerr400("WALLPAPER_FILE_INVALID")
	}
	doc, err := files.CreateWallpaperDocumentFromUpload(ctx, ref, req.MimeType)
	if err != nil {
		return nil, wallpaperUploadErr(err)
	}
	wp, err := r.deps.UserWallpapers.Create(ctx, userID, doc, domainWallpaperSettings(req.Settings), req.ForChat)
	if err != nil {
		r.log.Warn("user wallpaper create failed", zap.Int64("user_id", userID), zap.Int64("document_id", doc.ID), zap.Error(err))
		return nil, internalErr()
	}
	return tgUserWallpaper(wp, wp.Settings, userID), nil
}

func wallpaperUploadErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrWallpaperMimeInvalid):
		return tgerr400("WALLPAPER_MIME_INVALID")
	case errors.Is(err, domain.ErrWallpaperDimensionsInvalid):
		return tgerr400("WALLPAPER_DIMENSIONS_INVALID")
	case errors.Is(err, domain.ErrWallpaperFileInvalid),
		errors.Is(err, domain.ErrPhotoInvalid),
		errors.Is(err, domain.ErrDocumentInvalid): // includes ErrMediaContentBlocked
		return tgerr400("WALLPAPER_FILE_INVALID")
	case errors.Is(err, domain.ErrFilePartsInvalid):
		return filePartsInvalidErr()
	case errors.Is(err, domain.ErrFileTooLarge):
		return fileTooBigErr()
	case errors.Is(err, domain.ErrStorageFull):
		return storageFullErr()
	default:
		return internalErr()
	}
}

// onAccountGetWallPapers returns the caller's saved user-uploaded wallpapers
// (newest first, with the settings they were saved with) followed by the
// catalog (the server's gallery). Without saved ones the answer is the plain
// catalog, hash included.
func (r *Router) onAccountGetWallPapers(ctx context.Context, req *tg.AccountGetWallPapersRequest) (tg.AccountWallPapersClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	var clientHash int64
	if req != nil {
		clientHash = req.Hash
	}
	var saved []domain.SavedUserWallpaper
	if r.deps.UserWallpapers != nil && userID != 0 {
		if saved, err = r.deps.UserWallpapers.ListSaved(ctx, userID); err != nil {
			return nil, internalErr()
		}
	}
	catalogHash, catalog, err := r.catalogWallPapers(ctx)
	if err != nil {
		return nil, err
	}
	hash := catalogHash
	if len(saved) > 0 {
		hash = userWallPapersHash(catalogHash, saved)
	}
	if clientHash == hash {
		return &tg.AccountWallPapersNotModified{}, nil
	}
	list := make([]tg.WallPaperClass, 0, len(saved)+len(catalog))
	for _, entry := range saved {
		list = append(list, tgUserWallpaper(entry.Wallpaper, entry.Settings, userID))
	}
	list = append(list, catalog...)
	return &tg.AccountWallPapers{Hash: hash, Wallpapers: list}, nil
}

// userWallPapersHash changes whenever the saved list or its settings change.
func userWallPapersHash(catalogHash int64, saved []domain.SavedUserWallpaper) int64 {
	h := uint64(catalogHash)
	for _, entry := range saved {
		h = tdesktopHashUpdate(h, entry.Wallpaper.ID)
		h = tdesktopHashUpdate(h, wallpaperSettingsFingerprint(entry.Settings))
	}
	return int64(h & 0x7fffffffffffffff)
}

func wallpaperSettingsFingerprint(settings domain.WallpaperSettings) int64 {
	raw, err := json.Marshal(settings)
	if err != nil {
		return 0
	}
	f := fnv.New64a()
	_, _ = f.Write(raw)
	return int64(f.Sum64())
}

func (r *Router) onAccountGetWallPaper(ctx context.Context, req *tg.AccountGetWallPaperRequest) (tg.WallPaperClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req == nil {
		return nil, tgerr400("WALLPAPER_INVALID")
	}
	found, ok, err := r.lookupWallPaper(ctx, userID, req.Wallpaper)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, tgerr400("WALLPAPER_INVALID")
	}
	return found, nil
}

func (r *Router) onAccountGetMultiWallPapers(ctx context.Context, req *tg.AccountGetMultiWallPapersRequest) ([]tg.WallPaperClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	var wallpapers []tg.InputWallPaperClass
	if req != nil {
		wallpapers = req.Wallpapers
	}
	if len(wallpapers) > 100 {
		return nil, tgerr400("WALLPAPER_INVALID")
	}
	// Return the wallpapers that exist and skip unknown ones. Android asks
	// for every theme-accent pattern slug at once, and one slug from the
	// official catalog that this server lacks used to fail the whole call,
	// so none of the patterns loaded.
	found := make([]tg.WallPaperClass, 0, len(wallpapers))
	for _, input := range wallpapers {
		wallpaper, ok, err := r.lookupWallPaper(ctx, userID, input)
		if err != nil {
			return nil, err
		}
		if !ok {
			r.log.Debug("wallpaper reference skipped", wallpaperReferenceLogFields("account.getMultiWallPapers", input)...)
			continue
		}
		found = append(found, wallpaper)
	}
	return found, nil
}

// onAccountSaveWallPaper adds a user-uploaded wallpaper to the caller's list
// (with settings) or removes it (unsave). Catalog (gallery) wallpapers are
// the server's list, so saving one is an accepted no-op.
func (r *Router) onAccountSaveWallPaper(ctx context.Context, req *tg.AccountSaveWallPaperRequest) (bool, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if req == nil {
		return false, tgerr400("WALLPAPER_INVALID")
	}
	if _, _, ok, err := r.lookupCatalogWallPaper(ctx, req.Wallpaper); err != nil {
		return false, err
	} else if ok {
		return true, nil
	}
	wp, ok, err := r.resolveUserWallpaper(ctx, req.Wallpaper)
	if err != nil {
		return false, err
	}
	if !ok || userID == 0 {
		r.log.Info("wallpaper reference rejected", wallpaperReferenceLogFields("account.saveWallPaper", req.Wallpaper)...)
		return false, tgerr400("WALLPAPER_INVALID")
	}
	if req.Unsave {
		err = r.deps.UserWallpapers.Unsave(ctx, userID, wp.ID)
	} else {
		err = r.deps.UserWallpapers.Save(ctx, userID, wp.ID, domainWallpaperSettings(req.Settings))
	}
	if err != nil {
		if errors.Is(err, domain.ErrWallpaperNotFound) {
			return false, tgerr400("WALLPAPER_INVALID")
		}
		return false, internalErr()
	}
	return true, nil
}

// onAccountInstallWallPaper installs a wallpaper: a user-uploaded one goes to
// the top of the caller's list with the given settings. The active
// background itself is client state.
func (r *Router) onAccountInstallWallPaper(ctx context.Context, req *tg.AccountInstallWallPaperRequest) (bool, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if req == nil {
		return false, tgerr400("WALLPAPER_INVALID")
	}
	if _, _, ok, err := r.lookupCatalogWallPaper(ctx, req.Wallpaper); err != nil {
		return false, err
	} else if ok {
		return true, nil
	}
	wp, ok, err := r.resolveUserWallpaper(ctx, req.Wallpaper)
	if err != nil {
		return false, err
	}
	if !ok || userID == 0 {
		r.log.Info("wallpaper reference rejected", wallpaperReferenceLogFields("account.installWallPaper", req.Wallpaper)...)
		return false, tgerr400("WALLPAPER_INVALID")
	}
	if err := r.deps.UserWallpapers.Save(ctx, userID, wp.ID, domainWallpaperSettings(req.Settings)); err != nil {
		if errors.Is(err, domain.ErrWallpaperNotFound) {
			return false, tgerr400("WALLPAPER_INVALID")
		}
		return false, internalErr()
	}
	return true, nil
}

// onAccountResetWallPapers drops the caller's saved user-uploaded wallpapers;
// the catalog stays.
func (r *Router) onAccountResetWallPapers(ctx context.Context, _ *tg.AccountResetWallPapersRequest) (bool, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return false, internalErr()
	}
	if r.deps.UserWallpapers != nil && userID != 0 {
		if err := r.deps.UserWallpapers.Reset(ctx, userID); err != nil {
			return false, internalErr()
		}
	}
	return true, nil
}

// lookupWallPaper resolves a catalog or user-uploaded wallpaper for viewer.
func (r *Router) lookupWallPaper(ctx context.Context, viewerUserID int64, input tg.InputWallPaperClass) (tg.WallPaperClass, bool, error) {
	if found, _, ok, err := r.lookupCatalogWallPaper(ctx, input); err != nil || ok {
		return found, ok, err
	}
	wp, ok, err := r.resolveUserWallpaper(ctx, input)
	if err != nil || !ok {
		return nil, false, err
	}
	return tgUserWallpaper(wp, wp.Settings, viewerUserID), true, nil
}

// resolveUserWallpaper finds a user-uploaded wallpaper by inputWallPaper
// (id with the right access_hash) or inputWallPaperSlug.
func (r *Router) resolveUserWallpaper(ctx context.Context, input tg.InputWallPaperClass) (domain.UserWallpaper, bool, error) {
	if r.deps.UserWallpapers == nil {
		return domain.UserWallpaper{}, false, nil
	}
	var ref domain.UserWallpaperRef
	switch in := input.(type) {
	case *tg.InputWallPaper:
		if in.ID == 0 {
			return domain.UserWallpaper{}, false, nil
		}
		ref = domain.UserWallpaperRef{ID: in.ID, AccessHash: in.AccessHash}
	case *tg.InputWallPaperSlug:
		if in.Slug == "" {
			return domain.UserWallpaper{}, false, nil
		}
		ref = domain.UserWallpaperRef{Slug: in.Slug}
	default:
		return domain.UserWallpaper{}, false, nil
	}
	wp, ok, err := r.deps.UserWallpapers.Resolve(ctx, ref)
	if err != nil {
		r.log.Warn("user wallpaper resolve failed", zap.Error(err))
		return domain.UserWallpaper{}, false, internalErr()
	}
	return wp, ok, nil
}

// tgUserWallpaper projects a user-uploaded wallpaper; creator marks the
// viewer's own uploads.
func tgUserWallpaper(wp domain.UserWallpaper, settings domain.WallpaperSettings, viewerUserID int64) *tg.WallPaper {
	out := &tg.WallPaper{
		ID:         wp.ID,
		AccessHash: wp.AccessHash,
		Slug:       wp.Slug,
		Document:   tgDocument(wp.Document),
	}
	out.SetCreator(viewerUserID != 0 && wp.OwnerUserID == viewerUserID)
	if !settings.Empty() {
		out.SetSettings(tgWallpaperSettings(settings))
	}
	return out
}
