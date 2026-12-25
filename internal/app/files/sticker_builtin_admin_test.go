package files

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/seed/freeze"
)

// The bundled frozen-account mark set and any set of the system pack are
// built-in sets like the system-key ones: the admin panel can't archive,
// rename, reorder, delete or edit them, and the pre-check refuses them before
// a dry run. Nothing here deletes or rewrites the sets themselves.
func TestAdminRefusesChangesOfBuiltInSets(t *testing.T) {
	ctx := context.Background()
	svc, media := newOwnSetsTestService(t)
	builtIn := []domain.StickerSet{
		{ID: freeze.SetID, AccessHash: freeze.SetAccessHash, ShortName: "freeze", Title: "Freeze",
			Kind: domain.StickerSetKindEmoji, Emojis: true, DocumentIDs: []int64{}},
		{ID: 41, AccessHash: 41, ShortName: "syspackplain", Title: "T", Kind: domain.StickerSetKindStickers,
			PackID: domain.SystemStickerPackID, DocumentIDs: []int64{}},
		{ID: 42, AccessHash: 42, ShortName: "sysdice", Title: "T", Kind: domain.StickerSetKindSystem,
			SystemKey: "dice:🎲", DocumentIDs: []int64{}},
	}
	own := domain.StickerSet{ID: 43, AccessHash: 43, ShortName: "ownset", Title: "T", Kind: domain.StickerSetKindEmoji, Emojis: true, DocumentIDs: []int64{}}
	for _, set := range append(builtIn, own) {
		if err := media.PutStickerSet(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	for _, set := range builtIn {
		id := set.ID
		if err := svc.AdminCheckStickerSetChangeable(ctx, id); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d check err = %v", id, err)
		}
		if _, err := svc.AdminSetStickerSetArchived(ctx, id, true); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d archive err = %v", id, err)
		}
		if _, err := svc.AdminRenameStickerSet(ctx, id, "New"); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d rename err = %v", id, err)
		}
		if _, err := svc.AdminSetStickerSetSortOrder(ctx, id, 5); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d sort err = %v", id, err)
		}
		if _, err := svc.AdminDeleteStickerSet(ctx, id); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d delete err = %v", id, err)
		}
		if err := svc.ValidateAdminAddStickerToSet(ctx, id, "🙂"); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d add err = %v", id, err)
		}
		if _, _, err := svc.AdminRemoveStickerFromSet(ctx, id, 5); !errors.Is(err, domain.ErrStickerSetSystem) {
			t.Errorf("set %d remove err = %v", id, err)
		}
		stored, found, err := media.GetStickerSetByID(ctx, id)
		if err != nil || !found || stored.Deleted || stored.Archived || stored.Title != set.Title || stored.SortOrder != set.SortOrder {
			t.Errorf("set %d changed: %+v found=%v err=%v", id, stored, found, err)
		}
	}
	// The operator's own set stays fully manageable.
	if err := svc.AdminCheckStickerSetChangeable(ctx, own.ID); err != nil {
		t.Fatalf("own set check err = %v", err)
	}
	if changed, err := svc.AdminSetStickerSetArchived(ctx, own.ID, true); err != nil || !changed {
		t.Fatalf("own set archive changed=%v err=%v", changed, err)
	}
	if err := svc.AdminCheckStickerSetChangeable(ctx, 999); err != nil {
		t.Fatalf("missing set check err = %v (the command reports it)", err)
	}
}

// A built-in set that somehow got archived can still be unarchived: that
// only puts it back where the server needs it.
func TestAdminUnarchivesArchivedBuiltInSet(t *testing.T) {
	ctx := context.Background()
	svc, media := newOwnSetsTestService(t)
	set := domain.StickerSet{ID: freeze.SetID, AccessHash: freeze.SetAccessHash, ShortName: "freeze", Title: "Freeze",
		Kind: domain.StickerSetKindEmoji, Emojis: true, Archived: true, DocumentIDs: []int64{}}
	if err := media.PutStickerSet(ctx, set); err != nil {
		t.Fatal(err)
	}
	if changed, err := svc.AdminSetStickerSetArchived(ctx, set.ID, false); err != nil || !changed {
		t.Fatalf("unarchive changed=%v err=%v", changed, err)
	}
}
