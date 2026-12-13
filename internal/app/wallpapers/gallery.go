package wallpapers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/seed/appearance"
	"telesrv/internal/store"
)

// Gallery is the server's wallpaper gallery: the catalog part of
// account.getWallPapers, which the operator edits in the admin panel.
//
// Defaults: until the operator first edits it the gallery is not
// "customized" and is exactly the embedded default catalog
// (appearance.Default) of the running binary; account.getWallPapers answers
// as before the gallery existed, with a hash derived from that list
// (tdesktop.DefaultWallPapersHash). Whatever set the binary embeds is the
// default set, so it can be replaced wholesale: swap the seed JSON and its
// documents, copy the outgoing seed JSON into appearance/legacy/ (metadata
// only, no blobs), and the hash changes by itself.
//
// Archive: every wallpaper of every embedded catalog (the current one and
// the legacy copies, gallery entries and chat-theme wallpapers alike) is
// stored as a seed row with its catalog entry, plus the chat-theme slugs that
// alias it. Rows are never hard-deleted, so a wallpaper users installed (or a
// chat uses) keeps resolving when the default set changes or the operator
// hides or deletes it.
//
// The first edit lays the current defaults out as visible rows (in catalog
// order, every other seed row soft-deleted) and flips the gallery to
// customized; from then on the list is the live, not hidden rows by
// position. Reset flips it back and soft-deletes the operator's own
// wallpapers.
//
// Reads come from an in-process snapshot refreshed every SnapshotTTL and
// dropped after every change made through this service.
type Gallery struct {
	store   store.GalleryWallpaperStore
	now     func() time.Time
	ttl     time.Duration
	current appearance.Catalog
	legacy  []appearance.Catalog

	initOnce sync.Once
	defaults []domain.GalleryWallpaper
	archive  []domain.GalleryWallpaper
	// aliasOwner maps a chat-theme slug alias to the wallpaper of the newest
	// catalog that defines it.
	aliasOwner map[string]int64

	mu       sync.Mutex
	snap     domain.GalleryWallpaperSnapshot
	loadedAt time.Time
	loaded   bool
	// writeMu serializes the operator's edits (customize-then-edit).
	writeMu sync.Mutex
}

// SnapshotTTL bounds how stale a gallery read may be when another process
// changed the table.
const SnapshotTTL = 30 * time.Second

// GalleryOption adjusts the gallery.
type GalleryOption func(*Gallery)

// WithGalleryClock injects the clock (tests).
func WithGalleryClock(now func() time.Time) GalleryOption {
	return func(g *Gallery) {
		if now != nil {
			g.now = now
		}
	}
}

// WithGalleryCatalogs replaces the embedded catalogs (tests: a swapped
// default set).
func WithGalleryCatalogs(current appearance.Catalog, legacy []appearance.Catalog) GalleryOption {
	return func(g *Gallery) {
		g.current = current
		g.legacy = legacy
	}
}

// NewGallery creates the gallery on st.
func NewGallery(st store.GalleryWallpaperStore, opts ...GalleryOption) *Gallery {
	g := &Gallery{store: st, now: time.Now, ttl: SnapshotTTL}
	g.current = appearance.Default()
	g.legacy = appearance.Legacy()
	for _, opt := range opts {
		opt(g)
	}
	return g
}

func (g *Gallery) ready() bool { return g != nil && g.store != nil }

// init builds the default layout and the archive entries from the catalogs.
func (g *Gallery) init() {
	g.initOnce.Do(func() {
		byID := make(map[int64]int)
		add := func(wp appearance.Wallpaper, inGallery bool) {
			if wp.ID == 0 {
				return
			}
			if _, ok := byID[wp.ID]; ok {
				return
			}
			entry, err := seedGalleryWallpaper(wp)
			if err != nil {
				return
			}
			entry.Deleted = !inGallery
			byID[wp.ID] = len(g.archive)
			g.archive = append(g.archive, entry)
		}
		for i, wp := range g.current.Wallpapers {
			entry, err := seedGalleryWallpaper(wp)
			if err != nil || wp.ID == 0 {
				continue
			}
			entry.Position = i
			g.defaults = append(g.defaults, entry)
			add(wp, true)
		}
		catalogs := append([]appearance.Catalog{g.current}, g.legacy...)
		for _, catalog := range catalogs {
			for _, wp := range catalog.Wallpapers {
				add(wp, false)
			}
			for _, theme := range catalog.ChatThemes {
				for _, settings := range theme.Settings {
					add(settings.Wallpaper, false)
				}
			}
		}
		// A chat theme keeps its slug when its look changes, so the same
		// alias can name the current theme wallpaper and an archived one.
		// The newest catalog that defines an alias owns it (catalogs are in
		// that order); Resolve prefers the owner for rows that still carry
		// the alias from an earlier archive.
		g.aliasOwner = make(map[string]int64)
		for _, catalog := range catalogs {
			for alias, wp := range catalog.ThemeWallpaperAliases() {
				if _, claimed := g.aliasOwner[alias]; claimed {
					continue
				}
				if i, ok := byID[wp.ID]; ok && g.archive[i].AccessHash == wp.AccessHash {
					g.archive[i].Aliases = append(g.archive[i].Aliases, alias)
					g.aliasOwner[alias] = wp.ID
				}
			}
		}
		for i := range g.archive {
			sort.Strings(g.archive[i].Aliases)
		}
	})
}

// seedGalleryWallpaper turns a catalog entry into its seed row.
func seedGalleryWallpaper(wp appearance.Wallpaper) (domain.GalleryWallpaper, error) {
	raw, err := json.Marshal(wp)
	if err != nil {
		return domain.GalleryWallpaper{}, err
	}
	return domain.GalleryWallpaper{
		ID:         wp.ID,
		AccessHash: wp.AccessHash,
		Slug:       wp.Slug,
		Kind:       domain.GalleryWallpaperSeed,
		SeedData:   raw,
		Pattern:    wp.Pattern,
		Dark:       wp.Dark,
		Settings:   SeedWallpaperSettings(wp.Settings),
	}, nil
}

// SeedWallpaperSettings converts catalog settings the way the catalog is
// projected to wallPaperSettings: zero colours, intensity and rotation are
// absent.
func SeedWallpaperSettings(in appearance.WallpaperSettings) domain.WallpaperSettings {
	return domain.WallpaperSettings{
		Blur:                     in.Blur,
		Motion:                   in.Motion,
		HasBackgroundColor:       in.BackgroundColor != 0,
		BackgroundColor:          in.BackgroundColor,
		HasSecondBackgroundColor: in.SecondBackgroundColor != 0,
		SecondBackgroundColor:    in.SecondBackgroundColor,
		HasThirdBackgroundColor:  in.ThirdBackgroundColor != 0,
		ThirdBackgroundColor:     in.ThirdBackgroundColor,
		HasFourthBackgroundColor: in.FourthBackgroundColor != 0,
		FourthBackgroundColor:    in.FourthBackgroundColor,
		HasIntensity:             in.Intensity != 0,
		Intensity:                in.Intensity,
		HasRotation:              in.Rotation != 0,
		Rotation:                 in.Rotation,
	}
}

// Defaults returns the default layout: the current embedded catalog's
// gallery, in order.
func (g *Gallery) Defaults() []domain.GalleryWallpaper {
	g.init()
	out := make([]domain.GalleryWallpaper, len(g.defaults))
	for i, wp := range g.defaults {
		out[i] = wp.Clone()
	}
	return out
}

// Archive stores every embedded catalog wallpaper that is not stored yet
// (run at startup). On a customized gallery new defaults arrive hidden after
// the existing wallpapers, for the operator to show; wallpapers that are not
// in the current default gallery arrive soft-deleted.
func (g *Gallery) Archive(ctx context.Context) (int, error) {
	if !g.ready() {
		return 0, nil
	}
	g.init()
	if len(g.archive) == 0 {
		return 0, nil
	}
	snap, err := g.Snapshot(ctx)
	if err != nil {
		return 0, err
	}
	known := make(map[int64]bool, len(snap.Wallpapers))
	next := 0
	for _, wp := range snap.Wallpapers {
		known[wp.ID] = true
		if wp.Position >= next {
			next = wp.Position + 1
		}
	}
	entries := make([]domain.GalleryWallpaper, 0, len(g.archive))
	for i, wp := range g.archive {
		entry := wp.Clone()
		if snap.Customized && !known[entry.ID] {
			entry.Position = next
			next++
			entry.Hidden = true
		} else if !entry.Deleted {
			entry.Position = i
		}
		entries = append(entries, entry)
	}
	inserted, err := g.store.ArchiveSeedWallpapers(ctx, entries)
	g.invalidate()
	return inserted, err
}

// Snapshot returns the gallery, at most SnapshotTTL old.
func (g *Gallery) Snapshot(ctx context.Context) (domain.GalleryWallpaperSnapshot, error) {
	if !g.ready() {
		return domain.GalleryWallpaperSnapshot{}, nil
	}
	g.mu.Lock()
	if g.loaded && g.now().Sub(g.loadedAt) < g.ttl {
		snap := g.snap
		g.mu.Unlock()
		return snap, nil
	}
	g.mu.Unlock()
	snap, err := g.store.ListGalleryWallpapers(ctx)
	if err != nil {
		return domain.GalleryWallpaperSnapshot{}, err
	}
	g.mu.Lock()
	g.snap, g.loadedAt, g.loaded = snap, g.now(), true
	g.mu.Unlock()
	return snap, nil
}

func (g *Gallery) invalidate() {
	g.mu.Lock()
	g.loaded = false
	g.mu.Unlock()
}

// Resolve finds a stored wallpaper (any state) by (ID, AccessHash) or by
// Slug / alias; slug matches prefer listed, then hidden, then deleted rows.
// customized reports the gallery state so callers know whether the stored
// look (customized) or the embedded catalog (not customized) comes first.
func (g *Gallery) Resolve(ctx context.Context, ref domain.UserWallpaperRef) (wp domain.GalleryWallpaper, found, customized bool, err error) {
	if !g.ready() || (ref.ID == 0 && ref.Slug == "") {
		return domain.GalleryWallpaper{}, false, false, nil
	}
	snap, err := g.Snapshot(ctx)
	if err != nil {
		return domain.GalleryWallpaper{}, false, false, err
	}
	if ref.ID != 0 {
		for _, row := range snap.Wallpapers {
			if row.ID == ref.ID {
				if row.AccessHash != ref.AccessHash {
					return domain.GalleryWallpaper{}, false, snap.Customized, nil
				}
				return row.Clone(), true, snap.Customized, nil
			}
		}
		return domain.GalleryWallpaper{}, false, snap.Customized, nil
	}
	rank := func(row domain.GalleryWallpaper) int {
		switch {
		case row.Deleted:
			return 2
		case row.Hidden:
			return 1
		default:
			return 0
		}
	}
	g.init()
	owner := g.aliasOwner[ref.Slug]
	// Within a rank: an exact slug beats an alias, and among aliases the
	// newest catalog's owner beats rows that kept the alias from an earlier
	// catalog.
	tier := func(row domain.GalleryWallpaper) int {
		switch {
		case row.Slug == ref.Slug:
			return 0
		case owner != 0 && row.ID == owner:
			return 1
		default:
			return 2
		}
	}
	best := -1
	for i, row := range snap.Wallpapers {
		if !row.MatchesSlug(ref.Slug) {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		cur := snap.Wallpapers[best]
		if rank(row) < rank(cur) || (rank(row) == rank(cur) && tier(row) < tier(cur)) {
			best = i
		}
	}
	if best < 0 {
		return domain.GalleryWallpaper{}, false, snap.Customized, nil
	}
	return snap.Wallpapers[best].Clone(), true, snap.Customized, nil
}

// Listed returns the wallpapers account.getWallPapers shows when the
// gallery is customized; customized=false means "the embedded defaults".
func (g *Gallery) Listed(ctx context.Context) (customized bool, list []domain.GalleryWallpaper, err error) {
	snap, err := g.Snapshot(ctx)
	if err != nil || !snap.Customized {
		return false, nil, err
	}
	return true, snap.Listed(), nil
}

// AdminList is the admin page's view: the live wallpapers (hidden ones
// included) in order, or the defaults when not customized.
func (g *Gallery) AdminList(ctx context.Context) (customized bool, list []domain.GalleryWallpaper, err error) {
	if !g.ready() {
		return false, nil, domain.ErrGalleryWallpaperUnavailable
	}
	snap, err := g.Snapshot(ctx)
	if err != nil {
		return false, nil, err
	}
	if !snap.Customized {
		return false, g.Defaults(), nil
	}
	for _, wp := range snap.Wallpapers {
		if !wp.Deleted {
			list = append(list, wp.Clone())
		}
	}
	return true, list, nil
}

// ensureCustomized lays the defaults out on the first edit. Callers hold
// writeMu.
func (g *Gallery) ensureCustomized(ctx context.Context) error {
	snap, err := g.Snapshot(ctx)
	if err != nil {
		return err
	}
	if snap.Customized {
		return nil
	}
	if _, err := g.Archive(ctx); err != nil {
		return fmt.Errorf("archive default wallpapers: %w", err)
	}
	_, err = g.store.CustomizeGalleryWallpapers(ctx, g.Defaults())
	g.invalidate()
	return err
}

func (g *Gallery) liveRows(ctx context.Context) ([]domain.GalleryWallpaper, error) {
	g.invalidate()
	snap, err := g.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.GalleryWallpaper, 0, len(snap.Wallpapers))
	for _, wp := range snap.Wallpapers {
		if !wp.Deleted {
			out = append(out, wp)
		}
	}
	return out, nil
}

// AddImage puts an uploaded image wallpaper (doc already stored by the
// files service) at the top of the gallery.
func (g *Gallery) AddImage(ctx context.Context, doc domain.Document, edit domain.GalleryWallpaperEdit) (domain.GalleryWallpaper, error) {
	if doc.ID == 0 {
		return domain.GalleryWallpaper{}, domain.ErrGalleryWallpaperInvalid
	}
	if err := ValidateGalleryEdit(domain.GalleryWallpaperImage, false, edit); err != nil {
		return domain.GalleryWallpaper{}, err
	}
	return g.add(ctx, domain.GalleryWallpaper{Kind: domain.GalleryWallpaperImage, Document: &doc, Dark: edit.Dark, Settings: edit.Settings})
}

// AddFill puts a solid-colour or gradient wallpaper at the top of the
// gallery.
func (g *Gallery) AddFill(ctx context.Context, edit domain.GalleryWallpaperEdit) (domain.GalleryWallpaper, error) {
	if err := ValidateGalleryEdit(domain.GalleryWallpaperFill, false, edit); err != nil {
		return domain.GalleryWallpaper{}, err
	}
	return g.add(ctx, domain.GalleryWallpaper{Kind: domain.GalleryWallpaperFill, Dark: edit.Dark, Settings: edit.Settings})
}

func (g *Gallery) add(ctx context.Context, wp domain.GalleryWallpaper) (domain.GalleryWallpaper, error) {
	if !g.ready() {
		return domain.GalleryWallpaper{}, domain.ErrGalleryWallpaperUnavailable
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	if err := g.ensureCustomized(ctx); err != nil {
		return domain.GalleryWallpaper{}, err
	}
	live, err := g.liveRows(ctx)
	if err != nil {
		return domain.GalleryWallpaper{}, err
	}
	if len(live) >= domain.MaxGalleryWallpapers {
		return domain.GalleryWallpaper{}, fmt.Errorf("%w: the gallery holds at most %d wallpapers", domain.ErrGalleryWallpaperInvalid, domain.MaxGalleryWallpapers)
	}
	top := 0
	for i, row := range live {
		if i == 0 || row.Position < top {
			top = row.Position
		}
	}
	wp.Position = top - 1
	wp.CreatedAt = g.now().Unix()
	var created domain.GalleryWallpaper
	for attempt := 0; attempt < createAttempts; attempt++ {
		wp.ID = randInt63()
		wp.AccessHash = randInt63()
		if wp.Kind == domain.GalleryWallpaperImage {
			wp.Slug = randSlug()
		}
		created, err = g.store.CreateGalleryWallpaper(ctx, wp)
		if !errors.Is(err, domain.ErrWallpaperConflict) {
			break
		}
	}
	g.invalidate()
	return created, err
}

// SetHidden hides a wallpaper from the list or shows it again.
func (g *Gallery) SetHidden(ctx context.Context, id int64, hidden bool) error {
	return g.edit(ctx, func() (bool, error) { return g.store.SetGalleryWallpaperHidden(ctx, id, hidden) })
}

// Edit changes the look (dark flag, colours, intensity...) of a wallpaper.
func (g *Gallery) Edit(ctx context.Context, id int64, edit domain.GalleryWallpaperEdit) error {
	if !g.ready() {
		return domain.ErrGalleryWallpaperUnavailable
	}
	_, list, err := g.AdminList(ctx)
	if err != nil {
		return err
	}
	var target *domain.GalleryWallpaper
	for i := range list {
		if list[i].ID == id {
			target = &list[i]
			break
		}
	}
	if target == nil {
		return domain.ErrGalleryWallpaperNotFound
	}
	if err := ValidateGalleryEdit(target.Kind, target.Pattern, edit); err != nil {
		return err
	}
	return g.edit(ctx, func() (bool, error) { return g.store.UpdateGalleryWallpaper(ctx, id, edit) })
}

// Delete soft-deletes a wallpaper: gone from the list and the admin page,
// still resolvable for users who installed it.
func (g *Gallery) Delete(ctx context.Context, id int64) error {
	return g.edit(ctx, func() (bool, error) { return g.store.DeleteGalleryWallpaper(ctx, id) })
}

func (g *Gallery) edit(ctx context.Context, op func() (bool, error)) error {
	if !g.ready() {
		return domain.ErrGalleryWallpaperUnavailable
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	if err := g.ensureCustomized(ctx); err != nil {
		return err
	}
	ok, err := op()
	g.invalidate()
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrGalleryWallpaperNotFound
	}
	return nil
}

// Reorder sets the order of the live wallpapers; ids must name each of them
// exactly once.
func (g *Gallery) Reorder(ctx context.Context, ids []int64) error {
	if !g.ready() {
		return domain.ErrGalleryWallpaperUnavailable
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	if err := g.ensureCustomized(ctx); err != nil {
		return err
	}
	live, err := g.liveRows(ctx)
	if err != nil {
		return err
	}
	if len(ids) != len(live) {
		return fmt.Errorf("%w: the order must list all %d wallpapers", domain.ErrGalleryWallpaperInvalid, len(live))
	}
	known := make(map[int64]bool, len(live))
	for _, row := range live {
		known[row.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return domain.ErrGalleryWallpaperNotFound
		}
	}
	err = g.store.SetGalleryWallpaperOrder(ctx, ids)
	g.invalidate()
	return err
}

// Reset returns the gallery to the embedded defaults. The operator's own
// wallpapers are soft-deleted (they keep resolving).
func (g *Gallery) Reset(ctx context.Context) error {
	if !g.ready() {
		return domain.ErrGalleryWallpaperUnavailable
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	err := g.store.ResetGalleryWallpapers(ctx)
	g.invalidate()
	return err
}

// ValidateGalleryEdit checks a wallpaper look: colours are 24-bit RGB and
// set in order (2nd needs the 1st...), intensity -100..100 (pattern
// wallpapers; negative = dark pattern), rotation 0..359 in steps of 45
// (gradients). One to four colours: 2 make a linear gradient, 3-4 a
// freeform one. A fill needs at least one colour, a pattern at least one
// colour to draw on.
func ValidateGalleryEdit(kind domain.GalleryWallpaperKind, pattern bool, edit domain.GalleryWallpaperEdit) error {
	s := edit.Settings
	colors := []struct {
		has bool
		v   int
	}{
		{s.HasBackgroundColor, s.BackgroundColor},
		{s.HasSecondBackgroundColor, s.SecondBackgroundColor},
		{s.HasThirdBackgroundColor, s.ThirdBackgroundColor},
		{s.HasFourthBackgroundColor, s.FourthBackgroundColor},
	}
	count := 0
	for i, c := range colors {
		if !c.has {
			continue
		}
		if c.v < 0 || c.v > 0xFFFFFF {
			return fmt.Errorf("%w: colour %d is out of range", domain.ErrGalleryWallpaperInvalid, i+1)
		}
		// Android reads a colour of 0 as "no colour" (it ignores the
		// flags): a #000000 fill is dropped from its list and a 0 in a
		// gradient changes its shape. Near-black looks the same.
		if c.v == 0 {
			return fmt.Errorf("%w: colour %d is pure black (#000000), which Android treats as no colour; use #010101", domain.ErrGalleryWallpaperInvalid, i+1)
		}
		if i > 0 && !colors[i-1].has {
			return fmt.Errorf("%w: colour %d needs colour %d", domain.ErrGalleryWallpaperInvalid, i+1, i)
		}
		count++
	}
	if s.HasIntensity && (s.Intensity < -100 || s.Intensity > 100) {
		return fmt.Errorf("%w: intensity must be -100..100", domain.ErrGalleryWallpaperInvalid)
	}
	if s.HasRotation && (s.Rotation < 0 || s.Rotation > 359 || s.Rotation%45 != 0) {
		return fmt.Errorf("%w: rotation must be 0..315 in steps of 45", domain.ErrGalleryWallpaperInvalid)
	}
	if s.HasEmoticon {
		return fmt.Errorf("%w: gallery wallpapers carry no emoticon", domain.ErrGalleryWallpaperInvalid)
	}
	switch {
	case kind == domain.GalleryWallpaperFill && count == 0:
		return fmt.Errorf("%w: a colour wallpaper needs at least one colour", domain.ErrGalleryWallpaperInvalid)
	case pattern && count == 0:
		return fmt.Errorf("%w: a pattern wallpaper needs at least one colour", domain.ErrGalleryWallpaperInvalid)
	}
	return nil
}
