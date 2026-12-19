package files

import (
	"context"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 3 "stickers": sticker set edits on behalf of an editor (the
// owner, or the bot that created the set for the owner), and the edits of
// single stickers Telegram has (stickers.changeSticker, replaceSticker,
// setStickerSetThumb). The user-only methods in sticker_management.go are the
// same operations with a user editor.

// stickerSetEditableBy applies Telegram's rule: a user edits the sets they
// own; a bot edits only the sets it created, and when it names the owner the
// set must be that user's.
func stickerSetEditableBy(set domain.StickerSet, editor domain.StickerSetEditor) error {
	if editor.BotID != 0 {
		if set.CreatorBotID != editor.BotID {
			return domain.ErrStickerSetNotOwned
		}
		if editor.UserID != 0 && set.CreatorUserID != editor.UserID {
			return domain.ErrStickerSetNotOwned
		}
		return nil
	}
	if editor.UserID <= 0 {
		return domain.ErrStickerSetCreatorInvalid
	}
	if set.CreatorUserID != editor.UserID {
		return domain.ErrStickerSetNotOwned
	}
	return nil
}

func (s *Service) resolveEditableStickerSet(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef) (domain.StickerSet, []domain.Document, error) {
	if editor.UserID <= 0 && editor.BotID <= 0 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetCreatorInvalid
	}
	if ref.Kind != domain.StickerSetRefByID && ref.Kind != domain.StickerSetRefByShortName {
		return domain.StickerSet{}, nil, domain.ErrStickerSetInvalid
	}
	set, docs, found, err := s.ResolveStickerSet(ctx, ref)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if !found || set.ID == 0 || set.Deleted {
		return domain.StickerSet{}, nil, domain.ErrStickerSetInvalid
	}
	if ref.Kind == domain.StickerSetRefByID && set.AccessHash != ref.AccessHash {
		return domain.StickerSet{}, nil, domain.ErrStickerSetInvalid
	}
	if err := stickerSetEditableBy(set, editor); err != nil {
		return domain.StickerSet{}, nil, err
	}
	return set, docs, nil
}

// resolveEditableSticker finds a sticker (by its document) in a set the
// editor may edit; it returns the set's own copy of the document.
func (s *Service) resolveEditableSticker(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64) (domain.Document, domain.StickerSet, []domain.Document, error) {
	doc, err := s.loadStickerInputDocument(ctx, documentID, accessHash)
	if err != nil {
		return domain.Document{}, domain.StickerSet{}, nil, err
	}
	setID, setAccessHash, ok := doc.StickerSetRef()
	if !ok || setID == 0 {
		return domain.Document{}, domain.StickerSet{}, nil, domain.ErrStickerSetFileInvalid
	}
	set, docs, err := s.resolveEditableStickerSet(ctx, editor, domain.StickerSetRef{Kind: domain.StickerSetRefByID, ID: setID, AccessHash: setAccessHash})
	if err != nil {
		return domain.Document{}, domain.StickerSet{}, nil, err
	}
	if !containsInt64(set.DocumentIDs, documentID) {
		return domain.Document{}, domain.StickerSet{}, nil, domain.ErrStickerSetFileInvalid
	}
	for _, d := range docs {
		if d.ID == documentID {
			doc = d
			break
		}
	}
	return doc, set, docs, nil
}

// stickerItemEmojis is the emoji list of a new sticker: a Bot API emoji_list
// (1-20 single emoji) or the MTProto emoji string split into single emoji. A
// string that cannot be split stays one entry, as before.
func stickerItemEmojis(emojis []string, emoji string) ([]string, error) {
	if len(emojis) > 0 {
		if len(emojis) > domain.MaxStickerEmojis {
			return nil, domain.ErrStickerSetEmojiInvalid
		}
		out := make([]string, 0, len(emojis))
		seen := make(map[string]struct{}, len(emojis))
		for _, e := range emojis {
			e = strings.TrimSpace(e)
			if !domain.ValidStickerEmoji(e) {
				return nil, domain.ErrStickerSetEmojiInvalid
			}
			if _, dup := seen[e]; dup {
				continue
			}
			seen[e] = struct{}{}
			out = append(out, e)
		}
		return out, nil
	}
	emoji = strings.TrimSpace(emoji)
	if err := validateStickerEmoji(emoji); err != nil {
		return nil, err
	}
	parts := domain.SplitStickerEmojis(emoji)
	if len(parts) == 0 {
		return []string{emoji}, nil
	}
	if len(parts) > domain.MaxStickerEmojis {
		return nil, domain.ErrStickerSetEmojiInvalid
	}
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out, nil
}

func isMaskStickerSet(set domain.StickerSet) bool {
	return set.Kind == domain.StickerSetKindMasks || set.Masks
}

// setStickerMaskCoords stores mask coordinates on the sticker attribute of a
// mask; nil clears them.
func setStickerMaskCoords(doc domain.Document, coords *domain.MaskCoords) domain.Document {
	attrs := append([]domain.DocumentAttribute(nil), doc.Attributes...)
	for i := range attrs {
		if attrs[i].Kind != domain.DocAttrSticker {
			continue
		}
		if coords == nil {
			attrs[i].MaskCoords = nil
		} else {
			c := *coords
			attrs[i].MaskCoords = &c
		}
		break
	}
	doc.Attributes = attrs
	return doc
}

// setStickerAlt sets the main emoji of a sticker.
func setStickerAlt(doc domain.Document, emoji string) domain.Document {
	attrs := append([]domain.DocumentAttribute(nil), doc.Attributes...)
	for i := range attrs {
		if attrs[i].Kind == domain.DocAttrSticker || attrs[i].Kind == domain.DocAttrCustomEmoji {
			attrs[i].Alt = emoji
			break
		}
	}
	doc.Attributes = attrs
	return doc
}

func addDocumentToStickerPacksAll(packs []domain.StickerPack, emojis []string, documentID int64) []domain.StickerPack {
	for _, e := range emojis {
		packs = addDocumentToStickerPacks(packs, e, documentID)
	}
	return packs
}

func replaceDocumentByID(docs []domain.Document, doc domain.Document) []domain.Document {
	out := append([]domain.Document(nil), docs...)
	for i := range out {
		if out[i].ID == doc.ID {
			out[i] = doc
		}
	}
	return out
}

// prepareStickerItem loads, copies (when it belongs to another set) and
// shapes the document of a new sticker for set.
func (s *Service) prepareStickerItem(ctx context.Context, set domain.StickerSet, item domain.StickerSetItemInput) (domain.Document, []string, error) {
	doc, err := s.loadStickerMaterialDocument(ctx, item.DocumentID, item.DocumentAccessHash)
	if err != nil {
		return domain.Document{}, nil, err
	}
	doc, err = s.materialDocumentForStickerSet(ctx, doc, set.ID)
	if err != nil {
		return domain.Document{}, nil, err
	}
	emojis, err := stickerItemEmojis(item.Emojis, item.Emoji)
	if err != nil {
		return domain.Document{}, nil, err
	}
	doc, err = s.prepareStickerSetDocument(ctx, doc, set, emojis[0])
	if err != nil {
		return domain.Document{}, nil, err
	}
	if isMaskStickerSet(set) && item.MaskCoords != nil {
		doc = setStickerMaskCoords(doc, item.MaskCoords)
	}
	return doc, emojis, nil
}

// AddStickerToSetAs is stickers.addStickerToSet / Bot API addStickerToSet.
func (s *Service) AddStickerToSetAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error) {
	set, docs, err := s.resolveEditableStickerSet(ctx, editor, ref)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if len(set.DocumentIDs) >= domain.MaxStickerSetItemsFor(set.Kind, set.Emojis) {
		return domain.StickerSet{}, nil, domain.ErrStickerSetTooMuch
	}
	doc, err := s.loadStickerMaterialDocument(ctx, item.DocumentID, item.DocumentAccessHash)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if containsInt64(set.DocumentIDs, doc.ID) {
		return set, docs, nil
	}
	doc, emojis, err := s.prepareStickerItem(ctx, set, item)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if containsInt64(set.DocumentIDs, doc.ID) {
		return set, docs, nil
	}
	set.DocumentIDs = append(set.DocumentIDs, doc.ID)
	set.Count = len(set.DocumentIDs)
	set.Packs = addDocumentToStickerPacksAll(set.Packs, emojis, doc.ID)
	set.Keywords = upsertStickerKeywords(set.Keywords, parseStickerKeywords(doc.ID, item.Keywords))
	if set.ThumbDocumentID == 0 {
		setStickerSetThumbFromDocument(&set, doc)
	}
	set.Hash = stickerSetHash(set)
	docs = append(docs, doc)
	return s.persistStickerSetMutation(ctx, set, docs, []domain.Document{doc})
}

// RemoveStickerFromSetAs is stickers.removeStickerFromSet / Bot API
// deleteStickerFromSet.
func (s *Service) RemoveStickerFromSetAs(ctx context.Context, editor domain.StickerSetEditor, documentID int64, accessHash int64) (domain.StickerSet, []domain.Document, error) {
	doc, set, docs, err := s.resolveEditableSticker(ctx, editor, documentID, accessHash)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if len(set.DocumentIDs) <= 1 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetEmpty
	}
	idx := indexInt64(set.DocumentIDs, documentID)
	set.DocumentIDs = removeInt64At(set.DocumentIDs, idx)
	set.Count = len(set.DocumentIDs)
	set.Packs = removeDocumentFromStickerPacks(set.Packs, documentID)
	set.Keywords = removeStickerKeywords(set.Keywords, documentID)
	doc = detachStickerSetFromDocument(doc)
	docs = removeDocumentByID(docs, documentID)
	if set.ThumbDocumentID == documentID {
		clearStickerSetThumb(&set)
		if len(docs) > 0 {
			setStickerSetThumbFromDocument(&set, orderDocuments(docs, set.DocumentIDs)[0])
		}
	}
	set.Hash = stickerSetHash(set)
	return s.persistStickerSetMutation(ctx, set, docs, []domain.Document{doc})
}

// ChangeStickerPositionAs is stickers.changeStickerPosition / Bot API
// setStickerPositionInSet.
func (s *Service) ChangeStickerPositionAs(ctx context.Context, editor domain.StickerSetEditor, documentID int64, accessHash int64, position int) (domain.StickerSet, []domain.Document, error) {
	_, set, docs, err := s.resolveEditableSticker(ctx, editor, documentID, accessHash)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if position < 0 || position >= len(set.DocumentIDs) {
		return domain.StickerSet{}, nil, domain.ErrStickerSetPositionInvalid
	}
	from := indexInt64(set.DocumentIDs, documentID)
	set.DocumentIDs = moveInt64(set.DocumentIDs, from, position)
	docs = orderDocuments(docs, set.DocumentIDs)
	set.Hash = stickerSetHash(set)
	return s.persistStickerSetMutation(ctx, set, docs, nil)
}

// RenameStickerSetAs is stickers.renameStickerSet / Bot API
// setStickerSetTitle.
func (s *Service) RenameStickerSetAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, title string) (domain.StickerSet, []domain.Document, error) {
	set, docs, err := s.resolveEditableStickerSet(ctx, editor, ref)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	title = strings.TrimSpace(title)
	if err := validateStickerSetTitle(title); err != nil {
		return domain.StickerSet{}, nil, err
	}
	set.Title = title
	set.Hash = stickerSetHash(set)
	return s.persistStickerSetMutation(ctx, set, docs, nil)
}

// DeleteStickerSetAs is stickers.deleteStickerSet / Bot API deleteStickerSet.
// It returns the deleted set (its kind and owner tell whom to notify).
func (s *Service) DeleteStickerSetAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef) (domain.StickerSet, error) {
	set, _, err := s.resolveEditableStickerSet(ctx, editor, ref)
	if err != nil {
		return domain.StickerSet{}, err
	}
	if err := s.media.DeleteStickerSet(ctx, set.ID, set.CreatorUserID); err != nil {
		return domain.StickerSet{}, err
	}
	s.deleteCachedStickerSet(set)
	return set, nil
}

// ReplaceStickerAs is stickers.replaceSticker / Bot API replaceStickerInSet:
// the new sticker takes the old one's place.
func (s *Service) ReplaceStickerAs(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error) {
	old, set, docs, err := s.resolveEditableSticker(ctx, editor, documentID, accessHash)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	doc, emojis, err := s.prepareStickerItem(ctx, set, item)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if doc.ID == old.ID || containsInt64(set.DocumentIDs, doc.ID) {
		return domain.StickerSet{}, nil, domain.ErrStickerSetFileInvalid
	}
	idx := indexInt64(set.DocumentIDs, old.ID)
	ids := append([]int64(nil), set.DocumentIDs...)
	ids[idx] = doc.ID
	set.DocumentIDs = ids
	set.Packs = addDocumentToStickerPacksAll(removeDocumentFromStickerPacks(set.Packs, old.ID), emojis, doc.ID)
	set.Keywords = upsertStickerKeywords(removeStickerKeywords(set.Keywords, old.ID), parseStickerKeywords(doc.ID, item.Keywords))
	docs = append(removeDocumentByID(docs, old.ID), doc)
	if set.ThumbDocumentID == old.ID {
		setStickerSetThumbFromDocument(&set, doc)
	}
	set.Hash = stickerSetHash(set)
	return s.persistStickerSetMutation(ctx, set, docs, []domain.Document{doc, detachStickerSetFromDocument(old)})
}

// ChangeStickerAs is stickers.changeSticker / Bot API setStickerEmojiList,
// setStickerKeywords and setStickerMaskPosition.
func (s *Service) ChangeStickerAs(ctx context.Context, editor domain.StickerSetEditor, documentID, accessHash int64, change domain.StickerChange) (domain.StickerSet, []domain.Document, error) {
	doc, set, docs, err := s.resolveEditableSticker(ctx, editor, documentID, accessHash)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	if change.SetMaskCoords && !isMaskStickerSet(set) {
		return domain.StickerSet{}, nil, domain.ErrStickerMaskCoordsNotSupported
	}
	changed := false
	if change.SetEmojis {
		emojis, err := stickerItemEmojis(change.Emojis, "")
		if len(change.Emojis) == 0 {
			err = domain.ErrStickerSetEmojiInvalid
		}
		if err != nil {
			return domain.StickerSet{}, nil, err
		}
		set.Packs = addDocumentToStickerPacksAll(removeDocumentFromStickerPacks(set.Packs, doc.ID), emojis, doc.ID)
		doc = setStickerAlt(doc, emojis[0])
		changed = true
	}
	if change.SetKeywords {
		set.Keywords = upsertStickerKeywords(set.Keywords, parseStickerKeywords(doc.ID, change.Keywords))
	}
	if change.SetMaskCoords {
		doc = setStickerMaskCoords(doc, change.MaskCoords)
		changed = true
	}
	var changedDocs []domain.Document
	if changed {
		docs = replaceDocumentByID(docs, doc)
		changedDocs = []domain.Document{doc}
	}
	set.Hash = stickerSetHash(set)
	return s.persistStickerSetMutation(ctx, set, docs, changedDocs)
}

// SetStickerSetThumbAs is stickers.setStickerSetThumb / Bot API
// setStickerSetThumbnail and setCustomEmojiStickerSetThumbnail.
func (s *Service) SetStickerSetThumbAs(ctx context.Context, editor domain.StickerSetEditor, ref domain.StickerSetRef, in domain.StickerSetThumbInput) (domain.StickerSet, []domain.Document, error) {
	set, docs, err := s.resolveEditableStickerSet(ctx, editor, ref)
	if err != nil {
		return domain.StickerSet{}, nil, err
	}
	emojiSet := set.Kind == domain.StickerSetKindEmoji || set.Emojis
	ordered := orderDocuments(docs, set.DocumentIDs)
	switch {
	case in.DocumentID != 0:
		if emojiSet {
			return domain.StickerSet{}, nil, domain.ErrStickerThumbInvalid
		}
		loaded, err := s.media.GetDocuments(ctx, []int64{in.DocumentID})
		if err != nil {
			return domain.StickerSet{}, nil, err
		}
		if len(loaded) != 1 || loaded[0].ID != in.DocumentID || loaded[0].AccessHash != in.AccessHash {
			return domain.StickerSet{}, nil, domain.ErrStickerThumbInvalid
		}
		thumb := loaded[0]
		sizeType := ""
		switch canonicalStickerMaterialMime(thumb.StickerSetMaterialMime()) {
		case stickerMaterialMimeWebP:
			sizeType = "s"
		case stickerMaterialMimeTGS:
			sizeType = "a"
		case stickerMaterialMimeWebM:
			sizeType = "v"
		default:
			return domain.StickerSet{}, nil, domain.ErrStickerThumbInvalid
		}
		set.ThumbFileDocumentID = thumb.ID
		set.Thumbs = []domain.PhotoSize{{
			Kind: domain.PhotoSizeKindDefault, Type: sizeType,
			W: domain.StickerSetThumbSide, H: domain.StickerSetThumbSide, Size: int(thumb.Size),
		}}
		set.ThumbDCID = thumb.DCID
		if set.ThumbDCID == 0 {
			set.ThumbDCID = s.dc
		}
		set.ThumbVersion++
	case in.CustomEmojiID != 0:
		if !emojiSet {
			return domain.StickerSet{}, nil, domain.ErrStickerThumbInvalid
		}
		var thumb domain.Document
		found := false
		for _, d := range ordered {
			if d.ID == in.CustomEmojiID {
				thumb, found = d, true
				break
			}
		}
		if !found {
			return domain.StickerSet{}, nil, domain.ErrStickerSetFileInvalid
		}
		setStickerSetThumbFromDocument(&set, thumb)
	default:
		version := set.ThumbVersion
		hadFile := set.ThumbFileDocumentID != 0
		set.ThumbFileDocumentID = 0
		clearStickerSetThumb(&set)
		if len(ordered) > 0 {
			setStickerSetThumbFromDocument(&set, ordered[0])
		}
		if hadFile && set.ThumbVersion <= version {
			set.ThumbVersion = version + 1
		}
	}
	set.Hash = stickerSetHash(set)
	return s.persistStickerSetMutation(ctx, set, docs, nil)
}
