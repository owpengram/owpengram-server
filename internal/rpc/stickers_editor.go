package rpc

import (
	"context"
	"errors"
	"fmt"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Bot API wave 3 "stickers": who edits a sticker set (the owner, or the bot
// that created it for the owner), the MTProto stickers.* methods Telegram
// has for single stickers (changeSticker, replaceSticker,
// setStickerSetThumb), bots calling stickers.* over MTProto, and downloads of
// a set's thumbnail file (inputStickerSetThumb).

// stickerSetEditorFiles is the optional part of FilesService that edits sets
// on behalf of an editor (app/files.Service has it).
type stickerSetEditorFiles interface {
	PrepareStickerFile(ctx context.Context, in domain.StickerFileInput) (domain.Document, error)
	AddStickerToSetAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error)
	RemoveStickerFromSetAs(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64) (domain.StickerSet, []domain.Document, error)
	ChangeStickerPositionAs(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64, position int) (domain.StickerSet, []domain.Document, error)
	RenameStickerSetAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, title string) (domain.StickerSet, []domain.Document, error)
	DeleteStickerSetAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef) (domain.StickerSet, error)
	ReplaceStickerAs(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error)
	ChangeStickerAs(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64, change domain.StickerChange) (domain.StickerSet, []domain.Document, error)
	SetStickerSetThumbAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, in domain.StickerSetThumbInput) (domain.StickerSet, []domain.Document, error)
}

func (r *Router) stickerEditorFiles() (stickerSetEditorFiles, bool) {
	if r.deps.Files == nil {
		return nil, false
	}
	files, ok := r.deps.Files.(stickerSetEditorFiles)
	return files, ok
}

// stickerSetEditor is the caller as a sticker set editor: a user edits their
// own sets, a bot the sets it created.
func (r *Router) stickerSetEditor(ctx context.Context) (domain.StickerSetEditor, domain.User, error) {
	if r.deps.Files == nil {
		return domain.StickerSetEditor{}, domain.User{}, internalErr()
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil || userID == 0 {
		return domain.StickerSetEditor{}, domain.User{}, internalErr()
	}
	if r.deps.Users != nil {
		self, found, err := r.deps.Users.ByID(ctx, userID, userID)
		if err == nil && found && self.Bot {
			return domain.StickerSetEditor{BotID: userID}, self, nil
		}
	}
	return domain.StickerSetEditor{UserID: userID}, domain.User{ID: userID}, nil
}

// stickerSetOwnerForBot resolves the user a bot creates a set for: a real
// user who has started the bot, as Telegram requires.
func (r *Router) stickerSetOwnerForBot(ctx context.Context, botID int64, input tg.InputUserClass) (int64, error) {
	if r.deps.Users == nil {
		return 0, userIDInvalidErr()
	}
	if _, self := input.(*tg.InputUserSelf); self {
		return 0, userIDInvalidErr()
	}
	user, found, err := r.userFromInput(ctx, botID, input)
	if err != nil {
		return 0, internalErr()
	}
	if !found || user.ID == 0 || user.Bot || user.Deleted {
		return 0, userIDInvalidErr()
	}
	started, err := r.botAPIUserStartedBot(ctx, botID, user.ID)
	if err != nil {
		return 0, internalErr()
	}
	if !started {
		return 0, peerIDInvalidErr()
	}
	return user.ID, nil
}

// notifyStickerSetOwner tells the set's owner (and a user editor, the same
// person) that their sets changed, like the @Stickers bot does.
func (r *Router) notifyStickerSetOwner(ctx context.Context, set domain.StickerSet) {
	kind := userStickerSetKind(set)
	r.invalidateStickerCatalog(kind)
	if set.CreatorUserID != 0 {
		r.pushStickerSetsUpdate(ctx, set.CreatorUserID, kind)
	}
}

func maskCoordsFromTG(coords tg.MaskCoords, ok bool) *domain.MaskCoords {
	if !ok {
		return nil
	}
	return &domain.MaskCoords{N: coords.N, X: coords.X, Y: coords.Y, Zoom: coords.Zoom}
}

func stickerSetItemFromTG(item tg.InputStickerSetItem) (domain.StickerSetItemInput, bool) {
	id, accessHash, ok := inputDocumentRef(item.Document)
	if !ok {
		return domain.StickerSetItemInput{}, false
	}
	coords, hasCoords := item.GetMaskCoords()
	return domain.StickerSetItemInput{
		DocumentID:         id,
		DocumentAccessHash: accessHash,
		Emoji:              item.Emoji,
		Keywords:           item.Keywords,
		MaskCoords:         maskCoordsFromTG(coords, hasCoords),
	}, true
}

func (r *Router) onStickersChangeSticker(ctx context.Context, req *tg.StickersChangeStickerRequest) (tg.MessagesStickerSetClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	files, ok := r.stickerEditorFiles()
	if !ok {
		return nil, internalErr()
	}
	editor, _, err := r.stickerSetEditor(ctx)
	if err != nil {
		return nil, err
	}
	documentID, accessHash, ok := inputDocumentRef(req.Sticker)
	if !ok {
		return nil, stickerFileInvalidErr()
	}
	var change domain.StickerChange
	if emoji, ok := req.GetEmoji(); ok {
		parts := domain.SplitStickerEmojis(emoji)
		if len(parts) == 0 {
			return nil, stickerEmojiInvalidErr()
		}
		change.SetEmojis, change.Emojis = true, parts
	}
	if coords, ok := req.GetMaskCoords(); ok {
		change.SetMaskCoords, change.MaskCoords = true, maskCoordsFromTG(coords, true)
	}
	if keywords, ok := req.GetKeywords(); ok {
		change.SetKeywords, change.Keywords = true, keywords
	}
	set, docs, err := files.ChangeStickerAs(ctx, editor, documentID, accessHash, change)
	if err != nil {
		return nil, stickerSetManagementErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return tgMessagesStickerSet(set, docs), nil
}

func (r *Router) onStickersReplaceSticker(ctx context.Context, req *tg.StickersReplaceStickerRequest) (tg.MessagesStickerSetClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	files, ok := r.stickerEditorFiles()
	if !ok {
		return nil, internalErr()
	}
	editor, _, err := r.stickerSetEditor(ctx)
	if err != nil {
		return nil, err
	}
	documentID, accessHash, ok := inputDocumentRef(req.Sticker)
	if !ok {
		return nil, stickerFileInvalidErr()
	}
	item, ok := stickerSetItemFromTG(req.NewSticker)
	if !ok {
		return nil, stickerFileInvalidErr()
	}
	set, docs, err := files.ReplaceStickerAs(ctx, editor, documentID, accessHash, item)
	if err != nil {
		return nil, stickerSetManagementErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return tgMessagesStickerSet(set, docs), nil
}

func (r *Router) onStickersSetStickerSetThumb(ctx context.Context, req *tg.StickersSetStickerSetThumbRequest) (tg.MessagesStickerSetClass, error) {
	if req == nil {
		return nil, inputRequestInvalidErr()
	}
	files, ok := r.stickerEditorFiles()
	if !ok {
		return nil, internalErr()
	}
	editor, _, err := r.stickerSetEditor(ctx)
	if err != nil {
		return nil, err
	}
	ref, ok := stickerSetRefFromInput(req.Stickerset)
	if !ok {
		return nil, stickersetInvalidErr()
	}
	var in domain.StickerSetThumbInput
	if thumb, ok := req.GetThumb(); ok {
		if _, empty := thumb.(*tg.InputDocumentEmpty); !empty {
			id, accessHash, ok := inputDocumentRef(thumb)
			if !ok {
				return nil, stickerThumbInvalidErr()
			}
			in.DocumentID, in.AccessHash = id, accessHash
		}
	}
	if id, ok := req.GetThumbDocumentID(); ok {
		in.CustomEmojiID = id
	}
	set, docs, err := files.SetStickerSetThumbAs(ctx, editor, ref, in)
	if err != nil {
		return nil, stickerSetManagementErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return tgMessagesStickerSet(set, docs), nil
}

// stickerSetThumbLocationKey maps an inputStickerSetThumb download to the
// set's thumbnail file. Sets without one have no downloadable thumbnail.
func (r *Router) stickerSetThumbLocationKey(ctx context.Context, loc *tg.InputStickerSetThumb) (string, bool, error) {
	if loc == nil || r.deps.Files == nil {
		return "", false, nil
	}
	ref, ok := stickerSetRefFromInput(loc.Stickerset)
	if !ok {
		return "", false, nil
	}
	set, _, found, err := r.deps.Files.ResolveStickerSet(ctx, ref)
	if err != nil {
		return "", false, internalErr()
	}
	if !found || set.Deleted || set.ThumbFileDocumentID == 0 {
		return "", false, nil
	}
	if ref.Kind == domain.StickerSetRefByID && ref.AccessHash != set.AccessHash {
		return "", false, nil
	}
	return fmt.Sprintf("doc:%d", set.ThumbFileDocumentID), true, nil
}

func stickerThumbInvalidErr() error    { return tgerr400("STICKER_THUMB_PNG_NOPNG") }
func stickerThumbTGSInvalidErr() error { return tgerr400("STICKER_THUMB_TGS_NOTGS") }
func stickerMaskCoordsErr() error      { return tgerr400("STICKER_MASK_COORDS_NOT_SUPPORTED") }
func stickerPNGNoPNGErr() error        { return tgerr400("STICKER_PNG_NOPNG") }
func stickerPNGDimensionsErr() error   { return tgerr400("STICKER_PNG_DIMENSIONS") }
func stickerTGSNoTGSErr() error        { return tgerr400("STICKER_TGS_NOTGS") }
func stickerVideoNoWebMErr() error     { return tgerr400("STICKER_VIDEO_NOWEBM") }
func stickerVideoLongErr() error       { return tgerr400("STICKER_VIDEO_LONG") }
func stickerVideoBigErr() error        { return tgerr400("STICKER_VIDEO_BIG") }

// stickerFileErr maps the sticker file checks to Telegram's errors; ok is
// false for errors that are not about the file.
func stickerFileErr(err error) (error, bool) {
	switch {
	case errors.Is(err, domain.ErrStickerThumbInvalid):
		return stickerThumbInvalidErr(), true
	case errors.Is(err, domain.ErrStickerThumbTGSInvalid):
		return stickerThumbTGSInvalidErr(), true
	case errors.Is(err, domain.ErrStickerMaskCoordsNotSupported):
		return stickerMaskCoordsErr(), true
	case errors.Is(err, domain.ErrStickerPNGNoPNG):
		return stickerPNGNoPNGErr(), true
	case errors.Is(err, domain.ErrStickerPNGDimensions):
		return stickerPNGDimensionsErr(), true
	case errors.Is(err, domain.ErrStickerTGSNoTGS):
		return stickerTGSNoTGSErr(), true
	case errors.Is(err, domain.ErrStickerVideoNoWebM):
		return stickerVideoNoWebMErr(), true
	case errors.Is(err, domain.ErrStickerVideoLong):
		return stickerVideoLongErr(), true
	case errors.Is(err, domain.ErrStickerVideoBig):
		return stickerVideoBigErr(), true
	case errors.Is(err, domain.ErrStickerFileTooBig):
		return stickerFileInvalidErr(), true
	}
	return nil, false
}

// tgStickerSetThumbs keeps only path outlines (see there); a set with a
// thumbnail file also gets its downloadable size, which upload.getFile serves
// as inputStickerSetThumb.
func tgStickerSetThumbsOf(set domain.StickerSet) []tg.PhotoSizeClass {
	if set.ThumbFileDocumentID == 0 {
		return tgStickerSetThumbs(set.Thumbs)
	}
	sizes := make([]domain.PhotoSize, 0, len(set.Thumbs))
	for _, size := range set.Thumbs {
		if size.Kind == domain.PhotoSizeKindPath || (size.Downloadable() && size.Type != "") {
			sizes = append(sizes, size)
		}
	}
	return tgPhotoSizes(sizes)
}
