// Package wallpapers implements user-uploaded wallpapers
// (account.uploadWallPaper) and each user's list of saved ones: it assigns
// id/access_hash/slug, resolves inputWallPaper/inputWallPaperSlug references
// and keeps the saved list behind account.saveWallPaper/installWallPaper/
// resetWallPapers/getWallPapers. The image itself is stored by the files
// service before Create is called; catalog wallpapers stay in the seed
// catalog and never reach this package.
package wallpapers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// slugBytes random bytes give a 27-character URL-safe slug, the length of
// Telegram's own wallpaper slugs.
const slugBytes = 20

// createAttempts bounds retries after a (practically impossible) id or slug
// collision.
const createAttempts = 8

// Service is the user wallpaper service.
type Service struct {
	store store.UserWallpaperStore
	now   func() time.Time
}

// Option adjusts the service.
type Option func(*Service)

// WithClock injects the clock (tests).
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// NewService creates the service.
func NewService(st store.UserWallpaperStore, opts ...Option) *Service {
	s := &Service{store: st, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Service) ready() bool { return s != nil && s.store != nil }

// Create registers an uploaded wallpaper image (doc, already stored) of
// ownerUserID. Unless forChat, it also goes to the top of the owner's saved
// list with settings, as Telegram's account.uploadWallPaper does. A retried
// upload of the same document returns the first wallpaper.
func (s *Service) Create(ctx context.Context, ownerUserID int64, doc domain.Document, settings domain.WallpaperSettings, forChat bool) (domain.UserWallpaper, error) {
	if !s.ready() {
		return domain.UserWallpaper{}, domain.ErrWallpaperNotFound
	}
	if ownerUserID == 0 || doc.ID == 0 {
		return domain.UserWallpaper{}, domain.ErrWallpaperFileInvalid
	}
	var (
		wp  domain.UserWallpaper
		err error
	)
	for attempt := 0; attempt < createAttempts; attempt++ {
		wp, err = s.store.CreateUserWallpaper(ctx, domain.UserWallpaper{
			ID:          randInt63(),
			AccessHash:  randInt63(),
			Slug:        randSlug(),
			OwnerUserID: ownerUserID,
			Document:    doc,
			Settings:    settings,
			ForChat:     forChat,
			CreatedAt:   s.now().Unix(),
		})
		if !errors.Is(err, domain.ErrWallpaperConflict) {
			break
		}
	}
	if err != nil {
		return domain.UserWallpaper{}, err
	}
	if !forChat {
		if err := s.store.SaveUserWallpaper(ctx, ownerUserID, wp.ID, settings); err != nil {
			return domain.UserWallpaper{}, err
		}
	}
	return wp, nil
}

// Resolve finds a wallpaper by (ID, AccessHash) or Slug. An ID with a wrong
// access hash is not found, exactly like an unknown one.
func (s *Service) Resolve(ctx context.Context, ref domain.UserWallpaperRef) (domain.UserWallpaper, bool, error) {
	if !s.ready() {
		return domain.UserWallpaper{}, false, nil
	}
	if ref.ID != 0 {
		wp, ok, err := s.store.GetUserWallpaper(ctx, ref.ID)
		if err != nil || !ok {
			return domain.UserWallpaper{}, false, err
		}
		if wp.AccessHash != ref.AccessHash {
			return domain.UserWallpaper{}, false, nil
		}
		return wp, true, nil
	}
	if ref.Slug != "" {
		return s.store.GetUserWallpaperBySlug(ctx, ref.Slug)
	}
	return domain.UserWallpaper{}, false, nil
}

// Save puts the wallpaper at the top of userID's list with settings
// (account.saveWallPaper, account.installWallPaper).
func (s *Service) Save(ctx context.Context, userID, wallpaperID int64, settings domain.WallpaperSettings) error {
	if !s.ready() {
		return domain.ErrWallpaperNotFound
	}
	return s.store.SaveUserWallpaper(ctx, userID, wallpaperID, settings)
}

// Unsave removes the wallpaper from userID's list (account.saveWallPaper
// unsave).
func (s *Service) Unsave(ctx context.Context, userID, wallpaperID int64) error {
	if !s.ready() {
		return domain.ErrWallpaperNotFound
	}
	return s.store.UnsaveUserWallpaper(ctx, userID, wallpaperID)
}

// ListSaved returns userID's saved list, newest first.
func (s *Service) ListSaved(ctx context.Context, userID int64) ([]domain.SavedUserWallpaper, error) {
	if !s.ready() {
		return nil, nil
	}
	return s.store.ListSavedUserWallpapers(ctx, userID)
}

// Reset empties userID's saved list (account.resetWallPapers).
func (s *Service) Reset(ctx context.Context, userID int64) error {
	if !s.ready() {
		return nil
	}
	return s.store.ResetSavedUserWallpapers(ctx, userID)
}

// randInt63 returns a crypto-random positive 63-bit integer.
func randInt63() int64 {
	for {
		var b [8]byte
		_, _ = rand.Read(b[:])
		if v := int64(binary.BigEndian.Uint64(b[:]) & 0x7fffffffffffffff); v != 0 {
			return v
		}
	}
}

func randSlug() string {
	b := make([]byte, slugBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
