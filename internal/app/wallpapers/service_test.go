package wallpapers

import (
	"context"
	"errors"
	"testing"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func testDocument(id int64) domain.Document {
	return domain.Document{
		ID: id, AccessHash: id + 1, MimeType: "image/jpeg", DCID: 2, Size: 1000,
		Thumbs: []domain.PhotoSize{{Kind: domain.PhotoSizeKindDefault, Type: "m", W: 155, H: 320, Size: 100}},
	}
}

func savedIDs(t *testing.T, s *Service, userID int64) []int64 {
	t.Helper()
	list, err := s.ListSaved(context.Background(), userID)
	if err != nil {
		t.Fatalf("ListSaved: %v", err)
	}
	out := make([]int64, 0, len(list))
	for _, entry := range list {
		out = append(out, entry.Wallpaper.ID)
	}
	return out
}

func TestCreateResolveAndSavedList(t *testing.T) {
	ctx := context.Background()
	s := NewService(memory.NewUserWallpaperStore())
	const alice, bob = int64(11), int64(12)
	settings := domain.WallpaperSettings{Blur: true}

	listed, err := s.Create(ctx, alice, testDocument(100), settings, false)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if listed.ID <= 0 || listed.AccessHash <= 0 || len(listed.Slug) != 27 || listed.OwnerUserID != alice || !listed.Settings.Blur {
		t.Fatalf("created = %+v", listed)
	}
	forChat, err := s.Create(ctx, alice, testDocument(200), domain.WallpaperSettings{}, true)
	if err != nil {
		t.Fatalf("Create for_chat: %v", err)
	}
	if ids := savedIDs(t, s, alice); len(ids) != 1 || ids[0] != listed.ID {
		t.Fatalf("alice saved = %v, want only the non-for_chat upload", ids)
	}

	// A retried upload of the same document returns the first wallpaper.
	again, err := s.Create(ctx, alice, testDocument(100), settings, false)
	if err != nil || again.ID != listed.ID || again.Slug != listed.Slug {
		t.Fatalf("retry = %+v %v, want %d", again, err, listed.ID)
	}

	for _, ref := range []domain.UserWallpaperRef{
		{ID: forChat.ID, AccessHash: forChat.AccessHash},
		{Slug: forChat.Slug},
	} {
		got, ok, err := s.Resolve(ctx, ref)
		if err != nil || !ok || got.ID != forChat.ID || got.Document.ID != 200 {
			t.Fatalf("Resolve %+v = %+v %v %v", ref, got, ok, err)
		}
	}
	for _, ref := range []domain.UserWallpaperRef{
		{ID: forChat.ID},
		{ID: forChat.ID, AccessHash: forChat.AccessHash + 1},
		{Slug: "unknown"},
		{},
	} {
		if _, ok, err := s.Resolve(ctx, ref); ok || err != nil {
			t.Fatalf("Resolve %+v = ok %v err %v, want not found", ref, ok, err)
		}
	}

	// Bob saves alice's for_chat wallpaper; then his own order and reset.
	if err := s.Save(ctx, bob, forChat.ID, domain.WallpaperSettings{Motion: true}); err != nil {
		t.Fatalf("bob Save: %v", err)
	}
	if err := s.Save(ctx, bob, listed.ID, domain.WallpaperSettings{}); err != nil {
		t.Fatalf("bob Save: %v", err)
	}
	if ids := savedIDs(t, s, bob); len(ids) != 2 || ids[0] != listed.ID || ids[1] != forChat.ID {
		t.Fatalf("bob saved = %v, want newest first", ids)
	}
	list, _ := s.ListSaved(ctx, bob)
	if !list[1].Settings.Motion {
		t.Fatalf("bob saved settings = %+v, want motion", list[1].Settings)
	}
	if err := s.Save(ctx, bob, 424242, domain.WallpaperSettings{}); !errors.Is(err, domain.ErrWallpaperNotFound) {
		t.Fatalf("Save unknown = %v, want ErrWallpaperNotFound", err)
	}
	if err := s.Unsave(ctx, bob, listed.ID); err != nil {
		t.Fatal(err)
	}
	if ids := savedIDs(t, s, bob); len(ids) != 1 || ids[0] != forChat.ID {
		t.Fatalf("bob after unsave = %v", ids)
	}
	if err := s.Reset(ctx, bob); err != nil {
		t.Fatal(err)
	}
	if ids := savedIDs(t, s, bob); len(ids) != 0 {
		t.Fatalf("bob after reset = %v", ids)
	}
	if ids := savedIDs(t, s, alice); len(ids) != 1 {
		t.Fatalf("bob's reset touched alice: %v", ids)
	}
}

func TestCreateRejectsMissingDocument(t *testing.T) {
	s := NewService(memory.NewUserWallpaperStore())
	if _, err := s.Create(context.Background(), 1, domain.Document{}, domain.WallpaperSettings{}, false); !errors.Is(err, domain.ErrWallpaperFileInvalid) {
		t.Fatalf("err = %v, want ErrWallpaperFileInvalid", err)
	}
}
