package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

var _ store.GalleryWallpaperStore = (*GalleryWallpaperStore)(nil)

// GalleryWallpaperStore is the in-memory store.GalleryWallpaperStore.
type GalleryWallpaperStore struct {
	mu         sync.Mutex
	customized bool
	rows       map[int64]domain.GalleryWallpaper
}

// NewGalleryWallpaperStore creates an empty store.
func NewGalleryWallpaperStore() *GalleryWallpaperStore {
	return &GalleryWallpaperStore{rows: make(map[int64]domain.GalleryWallpaper)}
}

// ListGalleryWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) ListGalleryWallpapers(context.Context) (domain.GalleryWallpaperSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := domain.GalleryWallpaperSnapshot{Customized: s.customized}
	for _, wp := range s.rows {
		out.Wallpapers = append(out.Wallpapers, wp.Clone())
	}
	sort.Slice(out.Wallpapers, func(i, j int) bool {
		a, b := out.Wallpapers[i], out.Wallpapers[j]
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.ID < b.ID
	})
	return out, nil
}

// ArchiveSeedWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) ArchiveSeedWallpapers(_ context.Context, entries []domain.GalleryWallpaper) (int, error) {
	for _, wp := range entries {
		if wp.ID == 0 || wp.Kind != domain.GalleryWallpaperSeed || len(wp.SeedData) == 0 {
			return 0, domain.ErrGalleryWallpaperInvalid
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inserted := 0
	for _, wp := range entries {
		if existing, ok := s.rows[wp.ID]; ok {
			existing.Aliases = mergeAliases(existing.Aliases, wp.Aliases)
			s.rows[wp.ID] = existing
			continue
		}
		wp = wp.Clone()
		wp.Document = nil
		wp.Aliases = mergeAliases(nil, wp.Aliases)
		if wp.CreatedAt == 0 {
			wp.CreatedAt = time.Now().Unix()
		}
		s.rows[wp.ID] = wp
		inserted++
	}
	return inserted, nil
}

func mergeAliases(have, add []string) []string {
	set := make(map[string]bool, len(have)+len(add))
	for _, a := range have {
		set[a] = true
	}
	for _, a := range add {
		set[a] = true
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// CustomizeGalleryWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) CustomizeGalleryWallpapers(_ context.Context, layout []domain.GalleryWallpaper) (bool, error) {
	for _, wp := range layout {
		if wp.ID == 0 || wp.Kind != domain.GalleryWallpaperSeed {
			return false, domain.ErrGalleryWallpaperInvalid
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.customized {
		return false, nil
	}
	inLayout := make(map[int64]bool, len(layout))
	for i, entry := range layout {
		inLayout[entry.ID] = true
		row, ok := s.rows[entry.ID]
		if !ok || row.Kind != domain.GalleryWallpaperSeed {
			continue
		}
		row.Position = i
		row.Hidden = false
		row.Deleted = false
		row.Pattern = entry.Pattern
		row.Dark = entry.Dark
		row.Settings = entry.Settings
		s.rows[entry.ID] = row
	}
	for id, row := range s.rows {
		if row.Kind == domain.GalleryWallpaperSeed && !inLayout[id] {
			row.Deleted = true
			s.rows[id] = row
		}
	}
	s.customized = true
	return true, nil
}

// CreateGalleryWallpaper implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) CreateGalleryWallpaper(_ context.Context, wp domain.GalleryWallpaper) (domain.GalleryWallpaper, error) {
	if wp.ID == 0 || (wp.Kind != domain.GalleryWallpaperImage && wp.Kind != domain.GalleryWallpaperFill) ||
		(wp.Kind == domain.GalleryWallpaperImage && (wp.Document == nil || wp.Document.ID == 0)) {
		return domain.GalleryWallpaper{}, domain.ErrGalleryWallpaperInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, taken := s.rows[wp.ID]; taken {
		return domain.GalleryWallpaper{}, domain.ErrWallpaperConflict
	}
	wp = wp.Clone()
	wp.Deleted = false
	wp.SeedData = nil
	wp.Aliases = nil
	if wp.Kind == domain.GalleryWallpaperFill {
		wp.Document = nil
	}
	if wp.CreatedAt == 0 {
		wp.CreatedAt = time.Now().Unix()
	}
	s.rows[wp.ID] = wp
	return wp.Clone(), nil
}

// UpdateGalleryWallpaper implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) UpdateGalleryWallpaper(_ context.Context, id int64, edit domain.GalleryWallpaperEdit) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok || row.Deleted {
		return false, nil
	}
	row.Dark = edit.Dark
	row.Settings = edit.Settings
	s.rows[id] = row
	return true, nil
}

// SetGalleryWallpaperHidden implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) SetGalleryWallpaperHidden(_ context.Context, id int64, hidden bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok || row.Deleted {
		return false, nil
	}
	row.Hidden = hidden
	s.rows[id] = row
	return true, nil
}

// SetGalleryWallpaperOrder implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) SetGalleryWallpaperOrder(_ context.Context, ids []int64) error {
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			return domain.ErrGalleryWallpaperInvalid
		}
		seen[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if row, ok := s.rows[id]; !ok || row.Deleted {
			return domain.ErrGalleryWallpaperNotFound
		}
	}
	for i, id := range ids {
		row := s.rows[id]
		row.Position = i
		s.rows[id] = row
	}
	return nil
}

// DeleteGalleryWallpaper implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) DeleteGalleryWallpaper(_ context.Context, id int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok || row.Deleted {
		return false, nil
	}
	row.Deleted = true
	s.rows[id] = row
	return true, nil
}

// ResetGalleryWallpapers implements store.GalleryWallpaperStore.
func (s *GalleryWallpaperStore) ResetGalleryWallpapers(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.customized = false
	for id, row := range s.rows {
		if row.Kind != domain.GalleryWallpaperSeed && !row.Deleted {
			row.Deleted = true
			s.rows[id] = row
		}
	}
	return nil
}
