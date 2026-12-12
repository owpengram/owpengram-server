package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

var _ store.UserWallpaperStore = (*UserWallpaperStore)(nil)

type userWallpaperSave struct {
	settings domain.WallpaperSettings
	savedAt  int64
	seq      int64
}

// UserWallpaperStore is the in-memory store.UserWallpaperStore.
type UserWallpaperStore struct {
	mu         sync.RWMutex
	wallpapers map[int64]domain.UserWallpaper
	bySlug     map[string]int64
	saves      map[int64]map[int64]userWallpaperSave
	seq        int64
}

// NewUserWallpaperStore creates an empty store.
func NewUserWallpaperStore() *UserWallpaperStore {
	return &UserWallpaperStore{
		wallpapers: make(map[int64]domain.UserWallpaper),
		bySlug:     make(map[string]int64),
		saves:      make(map[int64]map[int64]userWallpaperSave),
	}
}

func cloneUserWallpaper(wp domain.UserWallpaper) domain.UserWallpaper {
	wp.Document = domain.CloneDocument(wp.Document)
	return wp
}

// CreateUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) CreateUserWallpaper(_ context.Context, wp domain.UserWallpaper) (domain.UserWallpaper, error) {
	if wp.ID == 0 || wp.OwnerUserID == 0 || wp.Slug == "" || wp.Document.ID == 0 {
		return domain.UserWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.wallpapers {
		if existing.OwnerUserID == wp.OwnerUserID && existing.Document.ID == wp.Document.ID {
			return cloneUserWallpaper(existing), nil
		}
	}
	if _, taken := s.wallpapers[wp.ID]; taken {
		return domain.UserWallpaper{}, domain.ErrWallpaperConflict
	}
	if _, taken := s.bySlug[wp.Slug]; taken {
		return domain.UserWallpaper{}, domain.ErrWallpaperConflict
	}
	if wp.CreatedAt == 0 {
		wp.CreatedAt = time.Now().Unix()
	}
	s.wallpapers[wp.ID] = cloneUserWallpaper(wp)
	s.bySlug[wp.Slug] = wp.ID
	return cloneUserWallpaper(wp), nil
}

// GetUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) GetUserWallpaper(_ context.Context, id int64) (domain.UserWallpaper, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	wp, ok := s.wallpapers[id]
	if !ok {
		return domain.UserWallpaper{}, false, nil
	}
	return cloneUserWallpaper(wp), true, nil
}

// GetUserWallpaperBySlug implements store.UserWallpaperStore.
func (s *UserWallpaperStore) GetUserWallpaperBySlug(_ context.Context, slug string) (domain.UserWallpaper, bool, error) {
	if slug == "" {
		return domain.UserWallpaper{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.bySlug[slug]
	if !ok {
		return domain.UserWallpaper{}, false, nil
	}
	return cloneUserWallpaper(s.wallpapers[id]), true, nil
}

// SaveUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) SaveUserWallpaper(_ context.Context, userID, wallpaperID int64, settings domain.WallpaperSettings) error {
	if userID == 0 {
		return domain.ErrWallpaperNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.wallpapers[wallpaperID]; !ok {
		return domain.ErrWallpaperNotFound
	}
	list := s.saves[userID]
	if list == nil {
		list = make(map[int64]userWallpaperSave)
		s.saves[userID] = list
	}
	s.seq++
	list[wallpaperID] = userWallpaperSave{settings: settings, savedAt: time.Now().Unix(), seq: s.seq}
	return nil
}

// UnsaveUserWallpaper implements store.UserWallpaperStore.
func (s *UserWallpaperStore) UnsaveUserWallpaper(_ context.Context, userID, wallpaperID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if list := s.saves[userID]; list != nil {
		delete(list, wallpaperID)
		if len(list) == 0 {
			delete(s.saves, userID)
		}
	}
	return nil
}

// ListSavedUserWallpapers implements store.UserWallpaperStore.
func (s *UserWallpaperStore) ListSavedUserWallpapers(_ context.Context, userID int64) ([]domain.SavedUserWallpaper, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := s.saves[userID]
	type entry struct {
		saved domain.SavedUserWallpaper
		seq   int64
	}
	entries := make([]entry, 0, len(list))
	for id, save := range list {
		wp, ok := s.wallpapers[id]
		if !ok {
			continue
		}
		entries = append(entries, entry{
			saved: domain.SavedUserWallpaper{Wallpaper: cloneUserWallpaper(wp), Settings: save.settings, SavedAt: save.savedAt},
			seq:   save.seq,
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].seq > entries[j].seq })
	out := make([]domain.SavedUserWallpaper, len(entries))
	for i, e := range entries {
		out[i] = e.saved
	}
	return out, nil
}

// ResetSavedUserWallpapers implements store.UserWallpaperStore.
func (s *UserWallpaperStore) ResetSavedUserWallpapers(_ context.Context, userID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.saves, userID)
	return nil
}
