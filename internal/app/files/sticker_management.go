package files

import (
	"context"
	"strings"

	"telesrv/internal/domain"
	"telesrv/internal/seed/freeze"
)

// The user editions of the sticker set edits (MTProto stickers.*, the
// @Stickers bot): the user edits the sets they own (wave3-stickers moved the
// bodies to sticker_editor.go, shared with bot editors).

func (s *Service) AddStickerToSet(ctx context.Context, actorUserID int64, ref domain.StickerSetRef, item domain.StickerSetItemInput) (domain.StickerSet, []domain.Document, error) {
	if actorUserID <= 0 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetCreatorInvalid
	}
	return s.AddStickerToSetAs(ctx, domain.StickerSetEditor{UserID: actorUserID}, ref, item)
}

func (s *Service) RemoveStickerFromSet(ctx context.Context, actorUserID int64, documentID int64, accessHash int64) (domain.StickerSet, []domain.Document, error) {
	if actorUserID <= 0 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetCreatorInvalid
	}
	return s.RemoveStickerFromSetAs(ctx, domain.StickerSetEditor{UserID: actorUserID}, documentID, accessHash)
}

func (s *Service) ChangeStickerPosition(ctx context.Context, actorUserID int64, documentID int64, accessHash int64, position int) (domain.StickerSet, []domain.Document, error) {
	if actorUserID <= 0 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetCreatorInvalid
	}
	return s.ChangeStickerPositionAs(ctx, domain.StickerSetEditor{UserID: actorUserID}, documentID, accessHash, position)
}

func (s *Service) RenameStickerSet(ctx context.Context, actorUserID int64, ref domain.StickerSetRef, title string) (domain.StickerSet, []domain.Document, error) {
	if actorUserID <= 0 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetCreatorInvalid
	}
	return s.RenameStickerSetAs(ctx, domain.StickerSetEditor{UserID: actorUserID}, ref, title)
}

func (s *Service) DeleteStickerSet(ctx context.Context, actorUserID int64, ref domain.StickerSetRef) (domain.StickerSetKind, error) {
	if actorUserID <= 0 {
		return "", domain.ErrStickerSetCreatorInvalid
	}
	set, err := s.DeleteStickerSetAs(ctx, domain.StickerSetEditor{UserID: actorUserID}, ref)
	if err != nil {
		return "", err
	}
	return set.Kind, nil
}

// AdminSetStickerSetArchived toggles a set's archived flag with no ownership
// check, so admins can hide/show any pack — including seed-imported and
// sticker-pack sets, which have no creator_user_id to match against.
// Built-in sets (stickerSetBuiltIn) are refused: archived, animated emoji /
// dice / status emoji would silently drop out of the emoji index and the
// clients' set lists. Unarchiving one that somehow got archived stays allowed
// as a repair.
func (s *Service) AdminSetStickerSetArchived(ctx context.Context, setID int64, archived bool) (bool, error) {
	set, found, err := s.media.GetStickerSetByID(ctx, setID)
	if err != nil {
		return false, err
	}
	if !found || set.Deleted {
		return false, domain.ErrStickerSetInvalid
	}
	if stickerSetBuiltIn(set) && archived {
		return false, domain.ErrStickerSetSystem
	}
	if set.Archived == archived {
		return false, nil
	}
	set.Archived = archived
	if err := s.media.UpdateStickerSet(ctx, set, nil); err != nil {
		return false, err
	}
	s.deleteCachedStickerSet(set)
	return true, nil
}

// AdminSetStickerSetSortOrder sets a set's display sort order with no
// ownership check; see AdminSetStickerSetArchived for why that's needed here.
func (s *Service) AdminSetStickerSetSortOrder(ctx context.Context, setID int64, order int) (bool, error) {
	set, found, err := s.media.GetStickerSetByID(ctx, setID)
	if err != nil {
		return false, err
	}
	if !found || set.Deleted {
		return false, domain.ErrStickerSetInvalid
	}
	if err := adminStickerSetLocked(set); err != nil {
		return false, err
	}
	if set.SortOrder == order {
		return false, nil
	}
	set.SortOrder = order
	if err := s.media.UpdateStickerSet(ctx, set, nil); err != nil {
		return false, err
	}
	s.deleteCachedStickerSet(set)
	return true, nil
}

// AdminRenameStickerSet renames a set with no ownership check; see
// AdminSetStickerSetArchived for why that's needed here.
func (s *Service) AdminRenameStickerSet(ctx context.Context, setID int64, title string) (domain.StickerSet, error) {
	title = strings.TrimSpace(title)
	if err := validateStickerSetTitle(title); err != nil {
		return domain.StickerSet{}, err
	}
	set, found, err := s.media.GetStickerSetByID(ctx, setID)
	if err != nil {
		return domain.StickerSet{}, err
	}
	if !found || set.Deleted {
		return domain.StickerSet{}, domain.ErrStickerSetInvalid
	}
	if err := adminStickerSetLocked(set); err != nil {
		return domain.StickerSet{}, err
	}
	set.Title = title
	set.Hash = stickerSetHash(set)
	if err := s.media.UpdateStickerSet(ctx, set, nil); err != nil {
		return domain.StickerSet{}, err
	}
	s.deleteCachedStickerSet(set)
	return set, nil
}

// AdminDeleteStickerSet deletes (soft-delete) a set with no ownership check;
// see AdminSetStickerSetArchived for why that's needed here. Safe to bypass
// ownership for: sticker_sets has no incoming foreign keys, so there's no
// cascade to worry about. Seed-imported sets will reappear on next restart
// if their source files are still under data/sticker-seed — this only
// removes the DB row. Sets owned by a sticker pack and system sets are
// refused (adminStickerSetLocked): remove the pack instead.
func (s *Service) AdminDeleteStickerSet(ctx context.Context, setID int64) (domain.StickerSetKind, error) {
	set, found, err := s.media.GetStickerSetByID(ctx, setID)
	if err != nil {
		return "", err
	}
	if !found || set.Deleted {
		return "", domain.ErrStickerSetInvalid
	}
	if err := adminStickerSetLocked(set); err != nil {
		return "", err
	}
	if err := s.media.AdminDeleteStickerSet(ctx, setID); err != nil {
		return "", err
	}
	s.deleteCachedStickerSet(set)
	return set.Kind, nil
}

// adminStickerSetLocked refuses an admin edit of a set's title, stickers,
// order or existence when it is a built-in set (stickerSetBuiltIn) or when a
// sticker pack owns the set (the next import would undo the edit).
// Archive/unarchive is checked by AdminSetStickerSetArchived.
func adminStickerSetLocked(set domain.StickerSet) error {
	if stickerSetBuiltIn(set) {
		return domain.ErrStickerSetSystem
	}
	if set.PackID != "" {
		return domain.ErrStickerSetFromPack
	}
	return nil
}

// stickerSetBuiltIn reports a set the server itself needs as it is: a system
// set (animated emoji, dice, status pack, ...: clients address them by system
// key and expect their exact content), any set of the system pack, and the
// bundled frozen-account mark set (SeedFreezeEmoji). The admin panel neither
// lists nor changes them.
func stickerSetBuiltIn(set domain.StickerSet) bool {
	return set.Kind == domain.StickerSetKindSystem ||
		set.PackID == domain.SystemStickerPackID ||
		set.ID == freeze.SetID
}

// AdminCheckStickerSetChangeable refuses (domain.ErrStickerSetSystem) an
// admin change of a built-in set before anything runs, so a dry run is
// refused the same way as the real command. A missing set passes: the
// command itself reports it.
func (s *Service) AdminCheckStickerSetChangeable(ctx context.Context, setID int64) error {
	set, found, err := s.media.GetStickerSetByID(ctx, setID)
	if err != nil {
		return err
	}
	if found && !set.Deleted && stickerSetBuiltIn(set) {
		return domain.ErrStickerSetSystem
	}
	return nil
}

func (s *Service) resolveOwnedStickerSet(ctx context.Context, actorUserID int64, ref domain.StickerSetRef) (domain.StickerSet, []domain.Document, error) {
	if actorUserID <= 0 {
		return domain.StickerSet{}, nil, domain.ErrStickerSetCreatorInvalid
	}
	return s.resolveEditableStickerSet(ctx, domain.StickerSetEditor{UserID: actorUserID}, ref)
}

func (s *Service) loadStickerInputDocument(ctx context.Context, documentID int64, accessHash int64) (domain.Document, error) {
	if documentID == 0 || accessHash == 0 {
		return domain.Document{}, domain.ErrStickerSetFileInvalid
	}
	docs, err := s.media.GetDocuments(ctx, []int64{documentID})
	if err != nil {
		return domain.Document{}, err
	}
	if len(docs) != 1 || docs[0].ID != documentID || docs[0].AccessHash != accessHash || !docs[0].IsStickerLike() {
		return domain.Document{}, domain.ErrStickerSetFileInvalid
	}
	return docs[0], nil
}

func (s *Service) loadStickerMaterialDocument(ctx context.Context, documentID int64, accessHash int64) (domain.Document, error) {
	if documentID == 0 || accessHash == 0 {
		return domain.Document{}, domain.ErrStickerSetFileInvalid
	}
	docs, err := s.media.GetDocuments(ctx, []int64{documentID})
	if err != nil {
		return domain.Document{}, err
	}
	if len(docs) != 1 || docs[0].ID != documentID || docs[0].AccessHash != accessHash || !docs[0].IsStickerSetMaterial() {
		return domain.Document{}, domain.ErrStickerSetFileInvalid
	}
	return docs[0], nil
}

func (s *Service) persistStickerSetMutation(ctx context.Context, set domain.StickerSet, docs []domain.Document, changedDocs []domain.Document) (domain.StickerSet, []domain.Document, error) {
	if err := s.media.UpdateStickerSet(ctx, set, changedDocs); err != nil {
		return domain.StickerSet{}, nil, err
	}
	ordered := orderDocuments(docs, set.DocumentIDs)
	s.cacheStickerSet(set, ordered)
	return set, ordered, nil
}

func (s *Service) deleteCachedStickerSet(set domain.StickerSet) {
	if s.stickerSetNegCache != nil {
		s.stickerSetNegCache.put(domain.StickerSetRef{Kind: domain.StickerSetRefByID, ID: set.ID})
		if set.ShortName != "" {
			s.stickerSetNegCache.put(domain.StickerSetRef{Kind: domain.StickerSetRefByShortName, ShortName: set.ShortName})
		}
	}
	if s.stickerSetCache != nil {
		s.stickerSetCache.delete(set)
	}
}

func addDocumentToStickerPacks(packs []domain.StickerPack, emoji string, documentID int64) []domain.StickerPack {
	out := copyStickerPacks(packs)
	for i := range out {
		if out[i].Emoticon == emoji {
			if !containsInt64(out[i].DocumentIDs, documentID) {
				out[i].DocumentIDs = append(out[i].DocumentIDs, documentID)
			}
			return out
		}
	}
	return append(out, domain.StickerPack{Emoticon: emoji, DocumentIDs: []int64{documentID}})
}

func removeDocumentFromStickerPacks(packs []domain.StickerPack, documentID int64) []domain.StickerPack {
	out := make([]domain.StickerPack, 0, len(packs))
	for _, pack := range packs {
		ids := removeInt64Value(pack.DocumentIDs, documentID)
		if len(ids) == 0 {
			continue
		}
		out = append(out, domain.StickerPack{Emoticon: pack.Emoticon, DocumentIDs: ids})
	}
	return out
}

func upsertStickerKeywords(in []domain.StickerKeyword, kw domain.StickerKeyword) []domain.StickerKeyword {
	out := removeStickerKeywords(in, kw.DocumentID)
	if len(kw.Keywords) == 0 {
		return out
	}
	return append(out, kw)
}

func removeStickerKeywords(in []domain.StickerKeyword, documentID int64) []domain.StickerKeyword {
	out := make([]domain.StickerKeyword, 0, len(in))
	for _, kw := range in {
		if kw.DocumentID == documentID {
			continue
		}
		out = append(out, domain.StickerKeyword{DocumentID: kw.DocumentID, Keywords: append([]string(nil), kw.Keywords...)})
	}
	return out
}

func detachStickerSetFromDocument(doc domain.Document) domain.Document {
	attrs := append([]domain.DocumentAttribute(nil), doc.Attributes...)
	for i := range attrs {
		if attrs[i].Kind != domain.DocAttrSticker && attrs[i].Kind != domain.DocAttrCustomEmoji {
			continue
		}
		attrs[i].StickerSetID = 0
		attrs[i].StickerSetAccessHash = 0
		attrs[i].Mask = false
		attrs[i].TextColor = false
		break
	}
	doc.Attributes = attrs
	return doc
}

func setStickerSetThumbFromDocument(set *domain.StickerSet, doc domain.Document) {
	set.ThumbDocumentID = doc.ID
	if set.ThumbFileDocumentID != 0 {
		return // wave3-stickers: a thumbnail file stays the set's icon
	}
	set.Thumbs = copyPhotoSizes(doc.Thumbs)
	set.ThumbDCID = doc.DCID
	set.ThumbVersion = 0
	if len(set.Thumbs) > 0 {
		set.ThumbVersion = 1
	}
}

func clearStickerSetThumb(set *domain.StickerSet) {
	set.ThumbDocumentID = 0
	if set.ThumbFileDocumentID != 0 {
		return // wave3-stickers: a thumbnail file stays the set's icon
	}
	set.Thumbs = nil
	set.ThumbDCID = 0
	set.ThumbVersion = 0
}

func copyStickerPacks(packs []domain.StickerPack) []domain.StickerPack {
	out := append([]domain.StickerPack(nil), packs...)
	for i := range out {
		out[i].DocumentIDs = append([]int64(nil), out[i].DocumentIDs...)
	}
	return out
}

func containsInt64(in []int64, value int64) bool {
	return indexInt64(in, value) >= 0
}

func indexInt64(in []int64, value int64) int {
	for i, v := range in {
		if v == value {
			return i
		}
	}
	return -1
}

func removeInt64At(in []int64, idx int) []int64 {
	out := append([]int64(nil), in[:idx]...)
	return append(out, in[idx+1:]...)
}

func removeInt64Value(in []int64, value int64) []int64 {
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if v != value {
			out = append(out, v)
		}
	}
	return out
}

func moveInt64(in []int64, from, to int) []int64 {
	out := append([]int64(nil), in...)
	if from == to {
		return out
	}
	value := out[from]
	out = append(out[:from], out[from+1:]...)
	if to >= len(out) {
		return append(out, value)
	}
	out = append(out[:to], append([]int64{value}, out[to:]...)...)
	return out
}

func removeDocumentByID(docs []domain.Document, documentID int64) []domain.Document {
	out := make([]domain.Document, 0, len(docs))
	for _, doc := range docs {
		if doc.ID != documentID {
			out = append(out, doc)
		}
	}
	return out
}
