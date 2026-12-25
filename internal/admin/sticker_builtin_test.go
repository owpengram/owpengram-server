package admin

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
)

// fakeBuiltInStickerSets answers the built-in pre-check for set 7 and counts
// every mutating call; the embedded interface panics on anything else.
type fakeBuiltInStickerSets struct {
	StickerSetsService
	mutations int
}

func (f *fakeBuiltInStickerSets) AdminCheckStickerSetChangeable(_ context.Context, setID int64) error {
	if setID == 7 {
		return domain.ErrStickerSetSystem
	}
	return nil
}

func (f *fakeBuiltInStickerSets) AdminSetStickerSetArchived(context.Context, int64, bool) (bool, error) {
	f.mutations++
	return true, nil
}

func (f *fakeBuiltInStickerSets) AdminSetStickerSetSortOrder(context.Context, int64, int) (bool, error) {
	f.mutations++
	return true, nil
}

func (f *fakeBuiltInStickerSets) AdminRenameStickerSet(_ context.Context, id int64, title string) (domain.StickerSet, error) {
	f.mutations++
	return domain.StickerSet{ID: id, Title: title}, nil
}

func (f *fakeBuiltInStickerSets) AdminDeleteStickerSet(context.Context, int64) (domain.StickerSetKind, error) {
	f.mutations++
	return domain.StickerSetKindStickers, nil
}

func (f *fakeBuiltInStickerSets) AdminRemoveStickerFromSet(_ context.Context, id int64, _ int64) (domain.StickerSet, []domain.Document, error) {
	f.mutations++
	return domain.StickerSet{ID: id, Count: 1}, nil, nil
}

// Archive, reorder, rename, delete and sticker removal of a built-in set
// (system set, system pack set, frozen-account mark) are refused, dry run or
// not, before anything changes; the refusal is audited as a failed command.
func TestStickerSetCommandsRefuseBuiltInSets(t *testing.T) {
	ctx := context.Background()
	sets := &fakeBuiltInStickerSets{}
	commands := newMemoryCommandRepo()
	svc := NewService(Dependencies{Commands: commands, StickerSets: sets, Now: fixedNow})
	meta := func(id string, dry bool) CommandMeta {
		return CommandMeta{CommandID: id, Actor: "ops", Reason: "x", DryRun: dry}
	}
	run := map[string]func(id string, dry bool, setID int64) error{
		"archive": func(id string, dry bool, setID int64) error {
			_, err := svc.SetStickerSetArchived(ctx, SetStickerSetArchivedRequest{CommandMeta: meta(id, dry), SetID: setID, Archived: true})
			return err
		},
		"order": func(id string, dry bool, setID int64) error {
			_, err := svc.SetStickerSetSortOrder(ctx, SetStickerSetSortOrderRequest{CommandMeta: meta(id, dry), SetID: setID, SortOrder: 3})
			return err
		},
		"rename": func(id string, dry bool, setID int64) error {
			_, err := svc.RenameStickerSet(ctx, RenameStickerSetRequest{CommandMeta: meta(id, dry), SetID: setID, Title: "New"})
			return err
		},
		"delete": func(id string, dry bool, setID int64) error {
			_, err := svc.DeleteStickerSet(ctx, DeleteStickerSetRequest{CommandMeta: meta(id, dry), SetID: setID})
			return err
		},
		"remove": func(id string, dry bool, setID int64) error {
			_, err := svc.RemoveStickerFromSet(ctx, RemoveStickerFromSetRequest{CommandMeta: meta(id, dry), SetID: setID, DocumentID: 9})
			return err
		},
	}
	for name, fn := range run {
		for _, dry := range []bool{true, false} {
			id := name + "-builtin"
			if dry {
				id += "-dry"
			}
			if err := fn(id, dry, 7); !errors.Is(err, domain.ErrStickerSetSystem) {
				t.Errorf("%s dry=%v err = %v, want ErrStickerSetSystem", name, dry, err)
			}
			if cmd := commands.items[id]; cmd.Status != domain.AdminCommandFailed {
				t.Errorf("%s dry=%v audit status = %q, want failed", name, dry, cmd.Status)
			}
		}
	}
	if sets.mutations != 0 {
		t.Fatalf("a built-in set was changed %d time(s)", sets.mutations)
	}
	// An ordinary set still goes through.
	for name, fn := range run {
		if err := fn(name+"-own", false, 8); err != nil {
			t.Errorf("%s of an own set err = %v", name, err)
		}
	}
	if sets.mutations != len(run) {
		t.Fatalf("own set mutations = %d, want %d", sets.mutations, len(run))
	}
	// Unarchiving is not refused: it only puts a set back.
	if _, err := svc.SetStickerSetArchived(ctx, SetStickerSetArchivedRequest{CommandMeta: meta("unarchive-builtin", false), SetID: 7, Archived: false}); err != nil {
		t.Fatalf("unarchive err = %v", err)
	}
}
