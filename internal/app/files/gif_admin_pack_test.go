package files

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// packLockStore is a store.GifCatalogStore holding two entries: one from a
// GIF pack, one uploaded in the panel. Only the methods the admin edits use
// are implemented.
type packLockStore struct {
	store.GifCatalogStore
	entries map[int64]domain.GifCatalogEntry
	writes  int
}

func (s *packLockStore) GifCatalogEntry(_ context.Context, id int64) (domain.GifCatalogEntry, bool, error) {
	e, ok := s.entries[id]
	return e, ok, nil
}
func (s *packLockStore) SetGifCatalogEnabled(_ context.Context, id int64, _ bool) (bool, error) {
	s.writes++
	_, ok := s.entries[id]
	return ok, nil
}
func (s *packLockStore) SetGifCatalogSortOrder(_ context.Context, id int64, _ int) (bool, error) {
	s.writes++
	_, ok := s.entries[id]
	return ok, nil
}
func (s *packLockStore) SetGifCatalogCategory(_ context.Context, id int64, _ string) (bool, error) {
	s.writes++
	_, ok := s.entries[id]
	return ok, nil
}
func (s *packLockStore) DeleteGifCatalogEntry(_ context.Context, id int64) (bool, error) {
	s.writes++
	_, ok := s.entries[id]
	return ok, nil
}

// A pack GIF's category, order and catalog membership belong to its pack --
// the next import would undo an edit -- so the panel refuses those edits;
// enable/disable survives imports and stays allowed. Panel uploads stay
// fully editable.
func TestAdminGifEditsRefusePackEntries(t *testing.T) {
	ctx := context.Background()
	st := &packLockStore{entries: map[int64]domain.GifCatalogEntry{
		1: {ID: 1, PackID: "owpengram-gifs", PackItemID: "hug"},
		2: {ID: 2},
	}}
	svc := NewService(nil, nil, 2, WithGifCatalog(st))

	if _, err := svc.AdminSetGifCatalogCategory(ctx, 1, "Love"); !errors.Is(err, domain.ErrGifCatalogEntryFromPack) {
		t.Fatalf("category on pack gif err = %v", err)
	}
	if _, err := svc.AdminSetGifCatalogSortOrder(ctx, 1, 5); !errors.Is(err, domain.ErrGifCatalogEntryFromPack) {
		t.Fatalf("sort order on pack gif err = %v", err)
	}
	if _, err := svc.AdminDeleteGifCatalogEntry(ctx, 1); !errors.Is(err, domain.ErrGifCatalogEntryFromPack) {
		t.Fatalf("delete on pack gif err = %v", err)
	}
	if st.writes != 0 {
		t.Fatalf("refused edits wrote %d times", st.writes)
	}
	if _, err := svc.AdminSetGifCatalogEnabled(ctx, 1, false); err != nil {
		t.Fatalf("disable pack gif: %v", err)
	}
	for name, edit := range map[string]func() (bool, error){
		"category": func() (bool, error) { return svc.AdminSetGifCatalogCategory(ctx, 2, "Love") },
		"order":    func() (bool, error) { return svc.AdminSetGifCatalogSortOrder(ctx, 2, 5) },
		"delete":   func() (bool, error) { return svc.AdminDeleteGifCatalogEntry(ctx, 2) },
	} {
		if ok, err := edit(); err != nil || !ok {
			t.Fatalf("%s on a panel upload = %v, %v", name, ok, err)
		}
	}
	if _, err := svc.AdminSetGifCatalogCategory(ctx, 99, "Love"); !errors.Is(err, domain.ErrGifCatalogEntryNotFound) {
		t.Fatalf("unknown id err = %v", err)
	}
}
