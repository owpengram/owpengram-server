package rpc

import (
	"context"
	"errors"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 3 "stickers": sticker sets a bot creates and edits for a user
// (uploadStickerFile, createNewStickerSet, addStickerToSet,
// setStickerPositionInSet, deleteStickerFromSet, replaceStickerInSet,
// setStickerEmojiList, setStickerKeywords, setStickerMaskPosition,
// setStickerSetTitle, setStickerSetThumbnail,
// setCustomEmojiStickerSetThumbnail, deleteStickerSet).
//
// As on Telegram: the set's owner is the user the bot names, who must have
// started the bot; the set name ends in "_by_<bot username>"; a bot edits only
// the sets it created. The owner sees the set like one made with @Stickers
// (installed, in their own sets, editable there) and every change reaches
// their clients the same way.

func (r *Router) botAPIStickerFiles() (stickerSetEditorFiles, error) {
	files, ok := r.stickerEditorFiles()
	if !ok {
		return nil, errors.New("METHOD_NOT_FOUND")
	}
	return files, nil
}

// botAPIStickerSetOwner checks the user_id a bot passes as a set's owner.
func (r *Router) botAPIStickerSetOwner(ctx context.Context, botID, userID int64) error {
	if userID <= 0 {
		return errors.New("USER_ID_INVALID")
	}
	if r.deps.Users != nil {
		user, found, err := r.deps.Users.ByID(ctx, botID, userID)
		if err != nil {
			return err
		}
		if !found || user.Deleted {
			return errors.New("USER_NOT_FOUND")
		}
		if user.Bot {
			return errors.New("USER_ID_INVALID")
		}
	}
	started, err := r.botAPIUserStartedBot(ctx, botID, userID)
	if err != nil {
		return err
	}
	if !started {
		return errors.New("USER_NOT_FOUND")
	}
	return nil
}

// botAPIStickerDocument turns a Bot API sticker file (new upload, file_id or,
// for static stickers, an HTTP URL) into a checked sticker document.
func (r *Router) botAPIStickerDocument(ctx context.Context, files stickerSetEditorFiles, botID int64, file domain.BotAPIFileInput, format, stickerType string, thumbnail bool) (domain.Document, error) {
	switch format {
	case domain.StickerFormatStatic, domain.StickerFormatAnimated, domain.StickerFormatVideo:
	default:
		return domain.Document{}, botAPITextError("Invalid sticker format specified")
	}
	ctx = domain.WithContentUploader(ctx, botID)
	in := domain.StickerFileInput{Format: format, StickerType: stickerType, Thumbnail: thumbnail}
	switch {
	case len(file.Bytes) > 0:
		in.Data, in.FileName, in.MimeType = file.Bytes, file.FileName, file.MimeType
	case file.RemoteURL != "":
		// Telegram fetches only static stickers by URL.
		if format != domain.StickerFormatStatic {
			return domain.Document{}, errors.New("FILE_ID_INVALID")
		}
		if r.deps.Files == nil {
			return domain.Document{}, errors.New("FILE_ID_INVALID")
		}
		doc, err := r.deps.Files.CreateDocumentFromURL(ctx, file.RemoteURL)
		if err != nil {
			return domain.Document{}, botAPIMediaErr(err)
		}
		in.DocumentID = doc.ID
	case file.LocationKey != "":
		id, ok := botAPIDocumentID(file.LocationKey)
		if !ok {
			return domain.Document{}, errors.New("FILE_ID_INVALID")
		}
		in.DocumentID = id
	default:
		return domain.Document{}, errors.New("FILE_ID_INVALID")
	}
	doc, err := files.PrepareStickerFile(ctx, in)
	if err != nil {
		return domain.Document{}, botAPIStickerErr(err)
	}
	return doc, nil
}

func (r *Router) botAPIStickerItem(ctx context.Context, files stickerSetEditorFiles, botID int64, sticker domain.BotAPIInputSticker, stickerType string) (domain.StickerSetItemInput, error) {
	doc, err := r.botAPIStickerDocument(ctx, files, botID, sticker.File, sticker.Format, stickerType, false)
	if err != nil {
		return domain.StickerSetItemInput{}, err
	}
	item := domain.StickerSetItemInput{
		DocumentID:         doc.ID,
		DocumentAccessHash: doc.AccessHash,
		Emojis:             append([]string(nil), sticker.Emojis...),
		Emoji:              strings.Join(sticker.Emojis, ""),
		Keywords:           strings.Join(sticker.Keywords, ","),
	}
	if stickerType == domain.StickerTypeMask && sticker.MaskPosition != nil {
		coords := *sticker.MaskPosition
		item.MaskCoords = &coords
	}
	return item, nil
}

// botAPIStickerByFileID resolves the sticker a file_id names.
func (r *Router) botAPIStickerByFileID(ctx context.Context, locationKey string) (domain.Document, error) {
	id, ok := botAPIDocumentID(locationKey)
	if !ok || r.deps.Files == nil {
		return domain.Document{}, errors.New("STICKER_INVALID")
	}
	doc, found, err := r.deps.Files.GetDocument(ctx, id)
	if err != nil {
		return domain.Document{}, err
	}
	if !found || !doc.IsStickerLike() {
		return domain.Document{}, errors.New("STICKER_INVALID")
	}
	return doc, nil
}

func botAPIStickerSetRef(name string) (domain.StickerSetRef, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.StickerSetRef{}, errors.New("STICKERSET_INVALID")
	}
	return domain.StickerSetRef{Kind: domain.StickerSetRefByShortName, ShortName: name}, nil
}

// BotAPIUploadStickerFile is uploadStickerFile: the file is checked and
// stored, and its file_id can then be used in InputSticker.
func (r *Router) BotAPIUploadStickerFile(ctx context.Context, botID, userID int64, file domain.BotAPIFileInput, format string) (domain.Document, error) {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return domain.Document{}, err
	}
	if err := r.botAPIStickerSetOwner(ctx, botID, userID); err != nil {
		return domain.Document{}, err
	}
	if len(file.Bytes) == 0 {
		return domain.Document{}, errors.New("FILE_ID_INVALID")
	}
	// The set type is not known yet: a file passes as a regular sticker
	// (512 px) or as a custom emoji (100x100). Both checks run before
	// anything is stored.
	doc, err := r.botAPIStickerDocument(ctx, files, botID, file, format, domain.StickerTypeRegular, false)
	if err != nil {
		if emoji, emojiErr := r.botAPIStickerDocument(ctx, files, botID, file, format, domain.StickerTypeCustomEmoji, false); emojiErr == nil {
			return emoji, nil
		}
	}
	return doc, err
}

// BotAPICreateNewStickerSet is createNewStickerSet.
func (r *Router) BotAPICreateNewStickerSet(ctx context.Context, botID int64, in domain.BotAPINewStickerSet) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	kind, ok := domain.StickerSetKindForType(in.StickerType)
	if !ok {
		return botAPITextError("Unsupported sticker type specified")
	}
	stickerType := in.StickerType
	if stickerType == "" {
		stickerType = domain.StickerTypeRegular
	}
	if err := r.botAPIStickerSetOwner(ctx, botID, in.UserID); err != nil {
		return err
	}
	bot, err := r.BotAPISelf(ctx, botID)
	if err != nil {
		return err
	}
	if !domain.ValidBotStickerSetShortName(in.Name, bot.Username) {
		return errors.New("PACK_SHORT_NAME_INVALID")
	}
	if len(in.Stickers) == 0 {
		return errors.New("STICKERS_EMPTY")
	}
	if len(in.Stickers) > domain.MaxBotStickerSetInitialItems {
		return errors.New("STICKERS_TOO_MUCH")
	}
	items := make([]domain.StickerSetItemInput, 0, len(in.Stickers))
	for _, sticker := range in.Stickers {
		item, err := r.botAPIStickerItem(ctx, files, botID, sticker, stickerType)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	set, _, err := r.deps.Files.CreateStickerSet(ctx, domain.CreateStickerSetRequest{
		CreatorUserID: in.UserID,
		CreatorBotID:  botID,
		BotUsername:   bot.Username,
		Title:         in.Title,
		ShortName:     in.Name,
		Kind:          kind,
		TextColor:     kind == domain.StickerSetKindEmoji && in.NeedsRepainting,
		Items:         items,
		Date:          int(r.clock.Now().Unix()),
	})
	if err != nil {
		return botAPIStickerErr(err)
	}
	if svc, ok := r.userStickerSetSvc(); ok {
		if err := svc.InstallUserStickerSet(ctx, in.UserID, set.ID, userStickerSetKind(set), false, int(r.clock.Now().Unix())); err != nil {
			return err
		}
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPIAddStickerToSet is addStickerToSet.
func (r *Router) BotAPIAddStickerToSet(ctx context.Context, botID, userID int64, name string, sticker domain.BotAPIInputSticker) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	if err := r.botAPIStickerSetOwner(ctx, botID, userID); err != nil {
		return err
	}
	ref, err := botAPIStickerSetRef(name)
	if err != nil {
		return err
	}
	set, err := r.botAPIEditableStickerSet(ctx, botID, userID, ref)
	if err != nil {
		return err
	}
	item, err := r.botAPIStickerItem(ctx, files, botID, sticker, domain.StickerTypeForSet(set))
	if err != nil {
		return err
	}
	set, _, err = files.AddStickerToSetAs(ctx, domain.StickerSetEditor{BotID: botID, UserID: userID}, ref, item)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// botAPIEditableStickerSet resolves a set the bot may edit, to learn its type
// before the sticker files are checked.
func (r *Router) botAPIEditableStickerSet(ctx context.Context, botID, userID int64, ref domain.StickerSetRef) (domain.StickerSet, error) {
	if r.deps.Files == nil {
		return domain.StickerSet{}, errors.New("STICKERSET_INVALID")
	}
	set, _, found, err := r.deps.Files.ResolveStickerSet(ctx, ref)
	if err != nil {
		return domain.StickerSet{}, err
	}
	if !found || set.Deleted || set.CreatorBotID != botID || (userID != 0 && set.CreatorUserID != userID) {
		return domain.StickerSet{}, errors.New("STICKERSET_INVALID")
	}
	return set, nil
}

// BotAPISetStickerPositionInSet is setStickerPositionInSet.
func (r *Router) BotAPISetStickerPositionInSet(ctx context.Context, botID int64, stickerKey string, position int) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	doc, err := r.botAPIStickerByFileID(ctx, stickerKey)
	if err != nil {
		return err
	}
	set, _, err := files.ChangeStickerPositionAs(ctx, domain.StickerSetEditor{BotID: botID}, doc.ID, doc.AccessHash, position)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPIDeleteStickerFromSet is deleteStickerFromSet.
func (r *Router) BotAPIDeleteStickerFromSet(ctx context.Context, botID int64, stickerKey string) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	doc, err := r.botAPIStickerByFileID(ctx, stickerKey)
	if err != nil {
		return err
	}
	set, _, err := files.RemoveStickerFromSetAs(ctx, domain.StickerSetEditor{BotID: botID}, doc.ID, doc.AccessHash)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPIReplaceStickerInSet is replaceStickerInSet.
func (r *Router) BotAPIReplaceStickerInSet(ctx context.Context, botID, userID int64, name, oldStickerKey string, sticker domain.BotAPIInputSticker) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	if err := r.botAPIStickerSetOwner(ctx, botID, userID); err != nil {
		return err
	}
	ref, err := botAPIStickerSetRef(name)
	if err != nil {
		return err
	}
	set, err := r.botAPIEditableStickerSet(ctx, botID, userID, ref)
	if err != nil {
		return err
	}
	old, err := r.botAPIStickerByFileID(ctx, oldStickerKey)
	if err != nil {
		return err
	}
	if setID, _, ok := old.StickerSetRef(); !ok || setID != set.ID {
		return errors.New("STICKER_INVALID")
	}
	item, err := r.botAPIStickerItem(ctx, files, botID, sticker, domain.StickerTypeForSet(set))
	if err != nil {
		return err
	}
	set, _, err = files.ReplaceStickerAs(ctx, domain.StickerSetEditor{BotID: botID, UserID: userID}, old.ID, old.AccessHash, item)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPIChangeSticker is setStickerEmojiList, setStickerKeywords and
// setStickerMaskPosition.
func (r *Router) BotAPIChangeSticker(ctx context.Context, botID int64, stickerKey string, change domain.StickerChange) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	doc, err := r.botAPIStickerByFileID(ctx, stickerKey)
	if err != nil {
		return err
	}
	set, _, err := files.ChangeStickerAs(ctx, domain.StickerSetEditor{BotID: botID}, doc.ID, doc.AccessHash, change)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPISetStickerSetTitle is setStickerSetTitle.
func (r *Router) BotAPISetStickerSetTitle(ctx context.Context, botID int64, name, title string) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	ref, err := botAPIStickerSetRef(name)
	if err != nil {
		return err
	}
	set, _, err := files.RenameStickerSetAs(ctx, domain.StickerSetEditor{BotID: botID}, ref, title)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPISetStickerSetThumbnail is setStickerSetThumbnail; a nil thumbnail
// drops it (the first sticker is the icon again).
func (r *Router) BotAPISetStickerSetThumbnail(ctx context.Context, botID, userID int64, name string, thumbnail *domain.BotAPIFileInput, format string) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	if err := r.botAPIStickerSetOwner(ctx, botID, userID); err != nil {
		return err
	}
	ref, err := botAPIStickerSetRef(name)
	if err != nil {
		return err
	}
	set, err := r.botAPIEditableStickerSet(ctx, botID, userID, ref)
	if err != nil {
		return err
	}
	if domain.StickerTypeForSet(set) == domain.StickerTypeCustomEmoji {
		return errors.New("STICKERSET_INVALID")
	}
	var in domain.StickerSetThumbInput
	if thumbnail != nil {
		doc, err := r.botAPIStickerDocument(ctx, files, botID, *thumbnail, format, "", true)
		if err != nil {
			return err
		}
		in.DocumentID, in.AccessHash = doc.ID, doc.AccessHash
	}
	set, _, err = files.SetStickerSetThumbAs(ctx, domain.StickerSetEditor{BotID: botID, UserID: userID}, ref, in)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPISetCustomEmojiStickerSetThumbnail is
// setCustomEmojiStickerSetThumbnail; customEmojiID 0 drops the thumbnail.
func (r *Router) BotAPISetCustomEmojiStickerSetThumbnail(ctx context.Context, botID int64, name string, customEmojiID int64) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	ref, err := botAPIStickerSetRef(name)
	if err != nil {
		return err
	}
	set, err := r.botAPIEditableStickerSet(ctx, botID, 0, ref)
	if err != nil {
		return err
	}
	if domain.StickerTypeForSet(set) != domain.StickerTypeCustomEmoji {
		return errors.New("STICKERSET_INVALID")
	}
	set, _, err = files.SetStickerSetThumbAs(ctx, domain.StickerSetEditor{BotID: botID}, ref, domain.StickerSetThumbInput{CustomEmojiID: customEmojiID})
	if err != nil {
		if errors.Is(err, domain.ErrStickerSetFileInvalid) {
			return errors.New("CUSTOM_EMOJI_ID_INVALID")
		}
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// BotAPIDeleteStickerSet is deleteStickerSet.
func (r *Router) BotAPIDeleteStickerSet(ctx context.Context, botID int64, name string) error {
	files, err := r.botAPIStickerFiles()
	if err != nil {
		return err
	}
	ref, err := botAPIStickerSetRef(name)
	if err != nil {
		return err
	}
	set, err := files.DeleteStickerSetAs(ctx, domain.StickerSetEditor{BotID: botID}, ref)
	if err != nil {
		return botAPIStickerErr(err)
	}
	r.notifyStickerSetOwner(ctx, set)
	return nil
}

// botAPIStickerErr maps sticker set errors to the markers internal/botapi
// turns into Telegram's texts.
func botAPIStickerErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrStickerPNGDimensions):
		return errors.New("STICKER_PNG_DIMENSIONS")
	case errors.Is(err, domain.ErrStickerPNGNoPNG):
		return errors.New("STICKER_PNG_NOPNG")
	case errors.Is(err, domain.ErrStickerTGSNoTGS):
		return errors.New("STICKER_TGS_NOTGS")
	case errors.Is(err, domain.ErrStickerVideoNoWebM):
		return errors.New("STICKER_VIDEO_NOWEBM")
	case errors.Is(err, domain.ErrStickerVideoLong):
		return errors.New("STICKER_VIDEO_LONG")
	case errors.Is(err, domain.ErrStickerVideoBig):
		return errors.New("STICKER_VIDEO_BIG")
	case errors.Is(err, domain.ErrStickerFileTooBig):
		return errors.New("STICKER_FILE_INVALID")
	case errors.Is(err, domain.ErrStickerThumbInvalid):
		return errors.New("STICKER_THUMB_PNG_NOPNG")
	case errors.Is(err, domain.ErrStickerThumbTGSInvalid):
		return errors.New("STICKER_THUMB_TGS_NOTGS")
	case errors.Is(err, domain.ErrStickerMaskCoordsNotSupported):
		return errors.New("STICKER_MASK_COORDS_NOT_SUPPORTED")
	case errors.Is(err, domain.ErrStickerSetShortNameInvalid):
		return errors.New("PACK_SHORT_NAME_INVALID")
	case errors.Is(err, domain.ErrStickerSetShortNameOccupied):
		return errors.New("PACK_SHORT_NAME_OCCUPIED")
	case errors.Is(err, domain.ErrStickerSetTitleInvalid):
		return errors.New("PACK_TITLE_INVALID")
	case errors.Is(err, domain.ErrStickerSetTypeInvalid):
		return errors.New("PACK_TYPE_INVALID")
	case errors.Is(err, domain.ErrStickerSetEmpty):
		return errors.New("STICKERS_EMPTY")
	case errors.Is(err, domain.ErrStickerSetTooMuch):
		return errors.New("STICKERS_TOO_MUCH")
	case errors.Is(err, domain.ErrStickerSetEmojiInvalid):
		return errors.New("STICKER_EMOJI_INVALID")
	case errors.Is(err, domain.ErrStickerSetFileInvalid), errors.Is(err, domain.ErrDocumentInvalid):
		return errors.New("STICKER_FILE_INVALID")
	case errors.Is(err, domain.ErrStickerSetPositionInvalid):
		return errors.New("STICKER_POSITION_INVALID")
	case errors.Is(err, domain.ErrStickerSetCreatorInvalid):
		return errors.New("USER_ID_INVALID")
	case errors.Is(err, domain.ErrStickerSetInvalid), errors.Is(err, domain.ErrStickerSetNotOwned):
		return errors.New("STICKERSET_INVALID")
	}
	return err
}
