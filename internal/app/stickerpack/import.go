package stickerpack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Store is the persistence an import needs (postgres.StickerPackStore).
type Store interface {
	StickerPack(ctx context.Context, packID string) (domain.InstalledStickerPack, bool, error)
	ListStickerPacks(ctx context.Context) ([]domain.InstalledStickerPack, error)
	// SaveStickerPack records an imported version; effects only for the
	// system pack.
	SaveStickerPack(ctx context.Context, pack domain.InstalledStickerPack, effects []domain.AvailableEffect) error
	DeleteStickerPack(ctx context.Context, packID string) (bool, error)
	// SystemPackEffects returns the installed system pack's effects.
	SystemPackEffects(ctx context.Context) ([]domain.AvailableEffect, bool, error)
	// StickerSetsByID returns the sets with these ids, soft-deleted ones
	// included.
	StickerSetsByID(ctx context.Context, ids []int64) (map[int64]domain.StickerSet, error)
	// StickerSetsOfPack returns the live sets a pack owns.
	StickerSetsOfPack(ctx context.Context, packID string) ([]domain.StickerSet, error)
	// LiveShortNameOwners maps lower(short_name) -> set id for live sets.
	LiveShortNameOwners(ctx context.Context, shortNames []string) (map[string]int64, error)
	// SystemKeyOwners maps system_key -> set id (any set, deleted or not).
	SystemKeyOwners(ctx context.Context, keys []string) (map[string]int64, error)
	Documents(ctx context.Context, ids []int64) (map[int64]domain.StickerPackDocumentState, error)
	// PutPackStickerSet creates or replaces a pack's set (restoring a
	// soft-deleted one) and registers its documents as referenced.
	PutPackStickerSet(ctx context.Context, set domain.StickerSet) error
	// SoftDeleteStickerSet deletes a set like the admin panel's Delete set:
	// its documents stay.
	SoftDeleteStickerSet(ctx context.Context, setID int64) error
	// ReplaceAvailableReactions makes the reactions catalog exactly this list.
	ReplaceAvailableReactions(ctx context.Context, reactions []domain.AvailableReaction) error
}

// Media stores documents and keeps the files service caches in step
// (files.Service satisfies it).
type Media interface {
	PutStickerPackDocument(ctx context.Context, doc domain.StickerPackDocument) (domain.Document, error)
	CacheStickerPackSet(set domain.StickerSet, docs []domain.Document)
	DropCachedStickerSet(set domain.StickerSet)
	SetAvailableEffects(effects []domain.AvailableEffect)
}

// Status is what an import did with a pack.
type Status string

const (
	StatusImported Status = "imported"
	StatusUpgraded Status = "upgraded"
	// StatusRepaired: same version, but some of its sets or files had gone
	// missing and were restored.
	StatusRepaired Status = "repaired"
	StatusUpToDate Status = "up_to_date"
	StatusOlder    Status = "older_version_ignored"
)

var (
	// ErrVersionContentChanged refuses a pack whose pack.json differs from
	// the imported one while carrying the same version.
	ErrVersionContentChanged = errors.New("pack content changed without a version bump")
	// ErrFileTooLarge marks a pack file over its limit.
	ErrFileTooLarge = errors.New("pack file is over the size limit")
	// ErrConflict refuses a pack whose pinned ids clash with data the
	// server holds for something else.
	ErrConflict = errors.New("pack conflicts with this server's data")
	// ErrSecondSystemPack refuses a system pack with another pack_id while
	// one is installed.
	ErrSecondSystemPack = errors.New("another system pack is already installed")
	// ErrSystemPackBuiltIn refuses a system pack anywhere but the server's
	// own system pack folder: it ships with the server and updates with it.
	ErrSystemPackBuiltIn = errors.New("the system pack is built into the server and updates with it; it can't be installed from the packs folder or uploaded")
)

// BuiltInSource is the Source recorded for the system pack the server ships.
const BuiltInSource = "built-in"

// SkippedSet is a pack set that was not imported: its short name belongs to
// another live set on this server.
type SkippedSet struct {
	SetID     int64  `json:"set_id,string"`
	ShortName string `json:"short_name"`
	Reason    string `json:"reason"`
}

// Result reports one pack import. Counts describe what was (or, for a dry
// run, would be) done.
type Result struct {
	PackID      string `json:"pack_id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	FromVersion int    `json:"from_version,omitempty"`
	Source      string `json:"source"`
	Status      Status `json:"status"`
	DryRun      bool   `json:"dry_run,omitempty"`
	Sets        int    `json:"sets"`
	Items       int    `json:"items"`
	// SetsCreated are new sets (or soft-deleted ones brought back).
	SetsCreated int `json:"sets_created"`
	// SetsAdopted were made by the old seed (no pack) and now belong to
	// the pack, keeping their ids, installs and archive state.
	SetsAdopted int `json:"sets_adopted"`
	// SetsUpdated already belonged to the pack and changed.
	SetsUpdated int `json:"sets_updated"`
	// SetsRemoved belonged to the pack and are no longer in it (soft-deleted).
	SetsRemoved int `json:"sets_removed"`
	// ItemsRemoved left a set that stays (their documents stay).
	ItemsRemoved int `json:"items_removed"`
	// Uploaded files became new stored bytes; Reused kept the bytes the
	// server already had under the pinned document id.
	Uploaded  int          `json:"uploaded"`
	Reused    int          `json:"reused"`
	Reactions int          `json:"reactions,omitempty"`
	Effects   int          `json:"effects,omitempty"`
	Skipped   []SkippedSet `json:"skipped,omitempty"`
	Error     string       `json:"error,omitempty"`
}

// PackSortBase is added to a pack set's featured_order to make its
// sort_order, so pack sets come before every set of the old sticker seed
// (whose orders start at -1000) and before sets made in the panel (0).
const PackSortBase = -1_000_000

// Importer applies sticker packs.
type Importer struct {
	store Store
	media Media
	log   *zap.Logger
	now   func() time.Time
	// mu serializes imports (start-up, rescan, admin upload).
	mu sync.Mutex
}

// NewImporter wires an importer. log may be nil.
func NewImporter(store Store, media Media, log *zap.Logger) *Importer {
	if log == nil {
		log = zap.NewNop()
	}
	return &Importer{store: store, media: media, log: log, now: time.Now}
}

func (im *Importer) configured() error {
	if im == nil || im.store == nil || im.media == nil {
		return fmt.Errorf("sticker pack importer is not configured")
	}
	return nil
}

// ImportDir imports every pack ScanDir finds in dir. A pack that fails is
// reported in its Result (and logged); the others still import.
func (im *Importer) ImportDir(ctx context.Context, dir string, dryRun bool) ([]Result, error) {
	if err := im.configured(); err != nil {
		return nil, err
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	packs, errs := ScanDir(dir)
	defer func() {
		for _, p := range packs {
			_ = p.Close()
		}
	}()
	for _, err := range errs {
		im.log.Warn("sticker pack skipped", zap.String("dir", dir), zap.Error(err))
	}
	results := make([]Result, 0, len(packs))
	for _, p := range packs {
		if p.Manifest.Kind == KindSystem {
			m := p.Manifest
			im.log.Warn("sticker pack skipped", zap.String("pack", m.PackID), zap.String("source", p.Source), zap.Error(ErrSystemPackBuiltIn))
			results = append(results, Result{PackID: m.PackID, Kind: m.Kind, Name: m.Name, Version: m.Version,
				Source: p.Source, DryRun: dryRun, Sets: len(m.Sets), Items: m.ItemCount(), Error: ErrSystemPackBuiltIn.Error()})
			continue
		}
		res, err := im.importLocked(ctx, p, dryRun)
		if err != nil {
			if ctx.Err() != nil {
				return results, ctx.Err()
			}
			res.Error = err.Error()
			im.log.Warn("sticker pack import failed",
				zap.String("pack", p.Manifest.PackID), zap.Int("version", p.Manifest.Version),
				zap.String("source", p.Source), zap.Error(err))
		}
		results = append(results, res)
	}
	return results, nil
}

// ImportSystem imports the system pack the server ships (an unpacked folder,
// or a .zip, at path) and repairs it when sets or files of it went missing.
// It runs at every start, before the packs folder; an unchanged pack costs a
// pack.json read and one look at the database. A missing path is reported as
// an error wrapping fs.ErrNotExist.
func (im *Importer) ImportSystem(ctx context.Context, path string) (Result, error) {
	if err := im.configured(); err != nil {
		return Result{}, err
	}
	p, err := OpenPack(path)
	if err != nil {
		return Result{}, fmt.Errorf("open system pack %s: %w", path, err)
	}
	defer p.Close()
	m := p.Manifest
	if m.Kind != KindSystem {
		return Result{PackID: m.PackID, Kind: m.Kind}, fmt.Errorf("system pack %s: pack %s is of kind %s, not system", path, m.PackID, m.Kind)
	}
	p.Source = BuiltInSource
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.importLocked(ctx, p, false)
}

// LoadSystemEffects hands the installed system pack's message effects to
// the files service (they live in memory). It reports whether a system pack
// is installed: then the old sticker seed must not run.
func (im *Importer) LoadSystemEffects(ctx context.Context) (bool, error) {
	if err := im.configured(); err != nil {
		return false, err
	}
	effects, found, err := im.store.SystemPackEffects(ctx)
	if err != nil || !found {
		return false, err
	}
	im.media.SetAvailableEffects(effects)
	return true, nil
}

// Import applies one pack. It is idempotent.
func (im *Importer) Import(ctx context.Context, p *Pack, dryRun bool) (Result, error) {
	if err := im.configured(); err != nil {
		return Result{}, err
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.importLocked(ctx, p, dryRun)
}

// docPlan is what happens to one pack document.
type docPlan struct {
	item   Item
	upload bool
}

// setPlan is what happens to one pack set.
type setPlan struct {
	set      Set
	existing domain.StickerSet
	found    bool // a row with this id exists (maybe deleted)
	action   string
	removed  int
}

const (
	actionCreate = "create"
	actionAdopt  = "adopt"
	actionUpdate = "update"
	actionKeep   = "keep"
	actionSkip   = "skip"
)

type plan struct {
	docs    []docPlan
	sets    []setPlan
	removed []domain.StickerSet
}

func (pl plan) work() bool {
	if len(pl.removed) > 0 {
		return true
	}
	for _, d := range pl.docs {
		if d.upload {
			return true
		}
	}
	for _, s := range pl.sets {
		if s.action != actionKeep && s.action != actionSkip {
			return true
		}
	}
	return false
}

func (im *Importer) importLocked(ctx context.Context, p *Pack, dryRun bool) (Result, error) {
	m := p.Manifest
	res := Result{PackID: m.PackID, Kind: m.Kind, Name: m.Name, Version: m.Version, Source: p.Source,
		DryRun: dryRun, Sets: len(m.Sets), Items: m.ItemCount()}
	if err := checkSizes(p); err != nil {
		return res, err
	}
	prev, havePrev, err := im.store.StickerPack(ctx, m.PackID)
	if err != nil {
		return res, err
	}
	if havePrev && prev.Kind != "" && prev.Kind != m.Kind {
		return res, fmt.Errorf("pack %s: kind %s, but the installed version is %s: %w", m.PackID, m.Kind, prev.Kind, ErrConflict)
	}
	switch {
	case !havePrev:
		res.Status = StatusImported
	case prev.Version > m.Version:
		res.Status, res.FromVersion = StatusOlder, prev.Version
		return res, nil
	case prev.Version == m.Version && prev.ManifestSHA256 != m.SHA256():
		res.FromVersion = prev.Version
		return res, fmt.Errorf("pack %s v%d: %w", m.PackID, m.Version, ErrVersionContentChanged)
	case prev.Version == m.Version:
		res.Status, res.FromVersion = StatusUpToDate, prev.Version
	default:
		res.Status, res.FromVersion = StatusUpgraded, prev.Version
	}
	if m.Kind == KindSystem && !havePrev {
		packs, err := im.store.ListStickerPacks(ctx)
		if err != nil {
			return res, err
		}
		for _, other := range packs {
			if other.Kind == KindSystem && other.PackID != m.PackID {
				return res, fmt.Errorf("pack %s: %w (%s)", m.PackID, ErrSecondSystemPack, other.PackID)
			}
		}
	}

	pl, err := im.plan(ctx, m)
	if err != nil {
		return res, err
	}
	if res.Status == StatusUpToDate {
		if !pl.work() {
			if m.Kind == KindSystem && !dryRun {
				im.media.SetAvailableEffects(packEffects(m))
			}
			res.Skipped = skippedOf(pl)
			return res, nil
		}
		res.Status = StatusRepaired
	}
	for _, d := range pl.docs {
		if d.upload {
			res.Uploaded++
		} else {
			res.Reused++
		}
	}
	for _, sp := range pl.sets {
		switch sp.action {
		case actionCreate:
			res.SetsCreated++
		case actionAdopt:
			res.SetsAdopted++
			res.ItemsRemoved += sp.removed
		case actionUpdate:
			res.SetsUpdated++
			res.ItemsRemoved += sp.removed
		}
	}
	res.SetsRemoved = len(pl.removed)
	res.Skipped = skippedOf(pl)
	if m.Kind == KindSystem {
		res.Reactions, res.Effects = len(m.Reactions), len(m.Effects)
	}
	if dryRun {
		return res, nil
	}
	if err := im.apply(ctx, p, pl); err != nil {
		return res, err
	}
	var effects []domain.AvailableEffect
	if m.Kind == KindSystem {
		effects = packEffects(m)
	}
	if err := im.store.SaveStickerPack(ctx, domain.InstalledStickerPack{
		PackID: m.PackID, Kind: m.Kind, Name: m.Name, Author: m.Author, Description: m.Description,
		Version: m.Version, ManifestSHA256: m.SHA256(), SetCount: len(m.Sets), ItemCount: m.ItemCount(),
		Source: p.Source, ImportedAt: im.now().UTC(),
	}, effects); err != nil {
		return res, err
	}
	if m.Kind == KindSystem {
		im.media.SetAvailableEffects(effects)
	}
	im.log.Info("sticker pack imported",
		zap.String("pack", m.PackID), zap.Int("version", m.Version), zap.String("status", string(res.Status)),
		zap.Int("sets_created", res.SetsCreated), zap.Int("sets_adopted", res.SetsAdopted),
		zap.Int("sets_updated", res.SetsUpdated), zap.Int("sets_removed", res.SetsRemoved),
		zap.Int("uploaded", res.Uploaded), zap.Int("reused", res.Reused), zap.Int("skipped", len(res.Skipped)))
	return res, nil
}

func skippedOf(pl plan) []SkippedSet {
	var out []SkippedSet
	for _, sp := range pl.sets {
		if sp.action == actionSkip {
			out = append(out, SkippedSet{SetID: sp.set.ID, ShortName: sp.set.ShortName,
				Reason: "the short name belongs to another set on this server"})
		}
	}
	return out
}

// checkSizes refuses a pack whose files are not the size pack.json says
// before anything is read or written.
func checkSizes(p *Pack) error {
	for _, it := range allItems(p.Manifest) {
		size, err := p.Assets.Size(it.File)
		if err != nil {
			return fmt.Errorf("document %d: %w", it.DocumentID, err)
		}
		if size != it.Size {
			return fmt.Errorf("document %d: %s is %d bytes, pack.json says %d", it.DocumentID, it.File, size, it.Size)
		}
		if it.Thumb != "" {
			size, err := p.Assets.Size(it.Thumb)
			if err != nil {
				return fmt.Errorf("document %d: %w", it.DocumentID, err)
			}
			if size > MaxThumbBytes {
				return fmt.Errorf("document %d: thumb %s is %d bytes, over the %d KB limit: %w", it.DocumentID, it.Thumb, size, MaxThumbBytes>>10, ErrFileTooLarge)
			}
		}
	}
	return nil
}

func allItems(m Manifest) []Item {
	out := make([]Item, 0, m.ItemCount())
	for _, s := range m.Sets {
		out = append(out, s.Items...)
	}
	return append(out, m.Documents...)
}

// plan compares the pack with what the server holds.
func (im *Importer) plan(ctx context.Context, m Manifest) (plan, error) {
	var pl plan
	setIDs := make([]int64, 0, len(m.Sets))
	shortNames := make([]string, 0, len(m.Sets))
	var keys []string
	for _, s := range m.Sets {
		setIDs = append(setIDs, s.ID)
		shortNames = append(shortNames, s.ShortName)
		if s.SystemKey != "" {
			keys = append(keys, s.SystemKey)
		}
	}
	existing, err := im.store.StickerSetsByID(ctx, setIDs)
	if err != nil {
		return pl, err
	}
	owners, err := im.store.LiveShortNameOwners(ctx, shortNames)
	if err != nil {
		return pl, err
	}
	keyOwners, err := im.store.SystemKeyOwners(ctx, keys)
	if err != nil {
		return pl, err
	}
	inPack := make(map[int64]bool, len(m.Sets))
	skippedDocs := map[int64]bool{}
	for _, s := range m.Sets {
		inPack[s.ID] = true
		sp := setPlan{set: s}
		sp.existing, sp.found = existing[s.ID]
		if sp.found {
			e := sp.existing
			if e.CreatorUserID != 0 || e.CreatorBotID != 0 {
				return pl, fmt.Errorf("set %s: id %d is a set made by a user or bot on this server: %w", s.ShortName, s.ID, ErrConflict)
			}
			if e.PackID != "" && e.PackID != m.PackID {
				return pl, fmt.Errorf("set %s: id %d belongs to pack %s: %w", s.ShortName, s.ID, e.PackID, ErrConflict)
			}
			if e.AccessHash != s.AccessHash && !e.Deleted {
				return pl, fmt.Errorf("set %s: id %d has another access_hash on this server: %w", s.ShortName, s.ID, ErrConflict)
			}
		}
		if s.SystemKey != "" {
			if owner, ok := keyOwners[s.SystemKey]; ok && owner != s.ID {
				return pl, fmt.Errorf("set %s: system_key %s is held by set %d on this server: %w", s.ShortName, s.SystemKey, owner, ErrConflict)
			}
		}
		if owner, ok := owners[strings.ToLower(s.ShortName)]; ok && owner != s.ID {
			sp.action = actionSkip
			for _, it := range s.Items {
				skippedDocs[it.DocumentID] = true
			}
			pl.sets = append(pl.sets, sp)
			continue
		}
		switch {
		case !sp.found || sp.existing.Deleted:
			sp.action = actionCreate
		case sp.existing.PackID == "":
			sp.action = actionAdopt
		default:
			want := buildSet(m, s, sp.existing)
			if sameSet(sp.existing, want) {
				sp.action = actionKeep
			} else {
				sp.action = actionUpdate
			}
		}
		if sp.found && !sp.existing.Deleted {
			keep := make(map[int64]bool, len(s.Items))
			for _, it := range s.Items {
				keep[it.DocumentID] = true
			}
			for _, id := range sp.existing.DocumentIDs {
				if !keep[id] {
					sp.removed++
				}
			}
		}
		pl.sets = append(pl.sets, sp)
	}
	current, err := im.store.StickerSetsOfPack(ctx, m.PackID)
	if err != nil {
		return pl, err
	}
	for _, set := range current {
		if !inPack[set.ID] {
			pl.removed = append(pl.removed, set)
		}
	}

	items := allItems(m)
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.DocumentID)
	}
	docs, err := im.store.Documents(ctx, ids)
	if err != nil {
		return pl, err
	}
	for _, it := range items {
		if skippedDocs[it.DocumentID] {
			continue
		}
		st, ok := docs[it.DocumentID]
		dp := docPlan{item: it}
		switch {
		case !ok:
			dp.upload = true
		case st.AccessHash != it.AccessHash:
			return pl, fmt.Errorf("document %d: it exists on this server with another access_hash: %w", it.DocumentID, ErrConflict)
		case st.BlobSHA256 == "":
			dp.upload = true // the bytes went missing: restore them
		case st.BlobSHA256 != it.SHA256 || st.BlobSize != it.Size:
			return pl, fmt.Errorf("document %d: it exists on this server with other content; a changed file needs a new document_id: %w", it.DocumentID, ErrConflict)
		}
		pl.docs = append(pl.docs, dp)
	}
	return pl, nil
}

// apply writes the plan: documents first (so a set never points at a
// document that is not there), then sets, removals, reactions.
func (im *Importer) apply(ctx context.Context, p *Pack, pl plan) error {
	m := p.Manifest
	stored := make(map[int64]domain.Document, len(pl.docs))
	for _, dp := range pl.docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		doc, err := im.putDocument(ctx, p, m, dp)
		if err != nil {
			return err
		}
		stored[doc.ID] = doc
	}
	for _, sp := range pl.sets {
		if sp.action == actionSkip {
			im.log.Warn("sticker pack set skipped: its short name is taken by another set",
				zap.String("pack", m.PackID), zap.String("short_name", sp.set.ShortName), zap.Int64("set_id", sp.set.ID))
			continue
		}
		existing := sp.existing
		if !sp.found || existing.Deleted {
			existing = domain.StickerSet{}
		}
		set := buildSet(m, sp.set, existing)
		if err := im.store.PutPackStickerSet(ctx, set); err != nil {
			return fmt.Errorf("set %s: %w", sp.set.ShortName, err)
		}
		docs := make([]domain.Document, 0, len(set.DocumentIDs))
		for _, id := range set.DocumentIDs {
			if d, ok := stored[id]; ok {
				docs = append(docs, d)
			}
		}
		im.media.CacheStickerPackSet(set, docs)
	}
	for _, set := range pl.removed {
		if err := im.store.SoftDeleteStickerSet(ctx, set.ID); err != nil {
			return fmt.Errorf("remove set %s: %w", set.ShortName, err)
		}
		im.media.DropCachedStickerSet(set)
	}
	if m.Kind == KindSystem {
		if err := im.store.ReplaceAvailableReactions(ctx, packReactions(m)); err != nil {
			return fmt.Errorf("reactions: %w", err)
		}
	}
	return nil
}

// owningSet finds the set an item belongs to (zero Set for a loose document).
func owningSet(m Manifest, docID int64) (Set, bool) {
	for _, s := range m.Sets {
		for _, it := range s.Items {
			if it.DocumentID == docID {
				return s, true
			}
		}
	}
	return Set{}, false
}

func (im *Importer) putDocument(ctx context.Context, p *Pack, m Manifest, dp docPlan) (domain.Document, error) {
	it := dp.item
	in := domain.StickerPackDocument{
		ID: it.DocumentID, AccessHash: it.AccessHash, Date: it.DateUnix(),
		MimeType: it.Mime, Size: it.Size,
		RawAttributes: it.Attributes, RawInlineThumbs: it.InlineThumbs,
	}
	if it.FileReference != "" {
		ref, _ := hex.DecodeString(it.FileReference)
		in.FileReference = ref
	}
	if it.Attributes == nil {
		set, inSet := owningSet(m, it.DocumentID)
		in.Attributes = deriveAttributes(set, inSet, it)
	}
	if it.Thumb != "" {
		thumb, err := readVerified(p.Assets, it.Thumb, it.ThumbSHA256)
		if err != nil {
			return domain.Document{}, fmt.Errorf("document %d: %w", it.DocumentID, err)
		}
		in.Thumb = thumb
	}
	if dp.upload {
		data, err := readItem(p.Assets, it)
		if err != nil {
			return domain.Document{}, err
		}
		in.Data = data
	}
	doc, err := im.media.PutStickerPackDocument(ctx, in)
	if err != nil {
		return domain.Document{}, fmt.Errorf("document %d: %w", it.DocumentID, err)
	}
	return doc, nil
}

// deriveAttributes builds the document attributes of a pack item
// (FORMAT.md section 4).
func deriveAttributes(set Set, inSet bool, it Item) []domain.DocumentAttribute {
	var attrs []domain.DocumentAttribute
	switch it.Mime {
	case MimeWebM:
		attrs = append(attrs,
			domain.DocumentAttribute{Kind: domain.DocAttrVideo, W: it.Width, H: it.Height, Duration: it.Duration, NoSound: true},
			domain.DocumentAttribute{Kind: domain.DocAttrFilename, FileName: "sticker.webm"})
	case MimeTGS:
		attrs = append(attrs,
			domain.DocumentAttribute{Kind: domain.DocAttrImageSize, W: it.Width, H: it.Height},
			domain.DocumentAttribute{Kind: domain.DocAttrFilename, FileName: "AnimatedSticker.tgs"})
	case MimeWebP:
		attrs = append(attrs,
			domain.DocumentAttribute{Kind: domain.DocAttrImageSize, W: it.Width, H: it.Height},
			domain.DocumentAttribute{Kind: domain.DocAttrFilename, FileName: "sticker.webp"})
	case MimePNG:
		attrs = append(attrs,
			domain.DocumentAttribute{Kind: domain.DocAttrImageSize, W: it.Width, H: it.Height},
			domain.DocumentAttribute{Kind: domain.DocAttrFilename, FileName: "sticker.png"})
	}
	if !inSet {
		return attrs
	}
	if set.Type == TypeEmoji {
		return append(attrs, domain.DocumentAttribute{Kind: domain.DocAttrCustomEmoji, Alt: it.AltText(),
			Free: set.IsFree(), TextColor: set.TextColor, StickerSetID: set.ID, StickerSetAccessHash: set.AccessHash})
	}
	attr := domain.DocumentAttribute{Kind: domain.DocAttrSticker, Alt: it.AltText(),
		StickerSetID: set.ID, StickerSetAccessHash: set.AccessHash, Mask: set.Type == TypeMasks}
	if it.MaskCoords != nil {
		attr.MaskCoords = &domain.MaskCoords{N: it.MaskCoords.N, X: it.MaskCoords.X, Y: it.MaskCoords.Y, Zoom: it.MaskCoords.Zoom}
	}
	return append(attrs, attr)
}

// buildSet is the sticker set row a pack set becomes. Admin and user state
// of an existing row (archived) is kept.
func buildSet(m Manifest, s Set, existing domain.StickerSet) domain.StickerSet {
	kind := domain.StickerSetKindStickers
	switch {
	case s.SystemKey != "":
		kind = domain.StickerSetKindSystem
	case s.Type == TypeEmoji:
		kind = domain.StickerSetKindEmoji
	case s.Type == TypeMasks:
		kind = domain.StickerSetKindMasks
	}
	// Pack sets lead their kind's lists: the old seed's sets sort from
	// -1000 (the server's own) and 0 (Telegram exports), so a pack set
	// adopted from the seed keeps its place in front of them.
	order := PackSortBase + s.Order()
	if s.SystemKey != "" {
		for i, other := range m.Sets {
			if other.ID == s.ID {
				order = i
			}
		}
	}
	docIDs := make([]int64, 0, len(s.Items))
	var packs []domain.StickerPack
	packIndex := map[string]int{}
	var keywords []domain.StickerKeyword
	for _, it := range s.Items {
		docIDs = append(docIDs, it.DocumentID)
		for _, e := range it.Emoji {
			i, ok := packIndex[e]
			if !ok {
				i = len(packs)
				packIndex[e] = i
				packs = append(packs, domain.StickerPack{Emoticon: e})
			}
			packs[i].DocumentIDs = append(packs[i].DocumentIDs, it.DocumentID)
		}
		if len(it.Keywords) > 0 {
			keywords = append(keywords, domain.StickerKeyword{DocumentID: it.DocumentID, Keywords: append([]string(nil), it.Keywords...)})
		}
	}
	return domain.StickerSet{
		ID:              s.ID,
		AccessHash:      s.AccessHash,
		ShortName:       s.ShortName,
		Title:           s.Title,
		Count:           len(s.Items),
		Hash:            s.Hash,
		Kind:            kind,
		Official:        s.Official,
		Animated:        s.Format == FormatAnimated,
		Videos:          s.Format == FormatVideo,
		Emojis:          s.Type == TypeEmoji,
		Masks:           s.Type == TypeMasks,
		TextColor:       s.Type == TypeEmoji && s.TextColor,
		Installed:       s.InstalledByDefault,
		Archived:        existing.Archived,
		ThumbDocumentID: s.ThumbID(),
		DocumentIDs:     docIDs,
		Packs:           packs,
		Keywords:        keywords,
		SortOrder:       order,
		SystemKey:       s.SystemKey,
		PackID:          m.PackID,
		FeaturedHidden:  !s.Featured,
	}
}

// sameSet reports whether a stored set already is exactly the pack's.
func sameSet(a, b domain.StickerSet) bool {
	if a.Hash != b.Hash || a.Title != b.Title || a.ShortName != b.ShortName || a.Kind != b.Kind ||
		a.SortOrder != b.SortOrder || a.SystemKey != b.SystemKey || a.PackID != b.PackID ||
		a.FeaturedHidden != b.FeaturedHidden || a.Count != b.Count || a.ThumbDocumentID != b.ThumbDocumentID ||
		len(a.DocumentIDs) != len(b.DocumentIDs) {
		return false
	}
	for i := range a.DocumentIDs {
		if a.DocumentIDs[i] != b.DocumentIDs[i] {
			return false
		}
	}
	return true
}

func packReactions(m Manifest) []domain.AvailableReaction {
	out := make([]domain.AvailableReaction, 0, len(m.Reactions))
	for i, r := range m.Reactions {
		out = append(out, domain.AvailableReaction{
			Reaction: r.Reaction, Title: r.Title, Inactive: r.Inactive, Premium: r.Premium,
			StaticIconID: r.StaticIcon, AppearAnimationID: r.AppearAnimation, SelectAnimationID: r.SelectAnimation,
			ActivateAnimationID: r.ActivateAnimation, EffectAnimationID: r.EffectAnimation,
			AroundAnimationID: r.AroundAnimation, CenterIconID: r.CenterIcon, Order: i,
		})
	}
	return out
}

func packEffects(m Manifest) []domain.AvailableEffect {
	out := make([]domain.AvailableEffect, 0, len(m.Effects))
	for i, e := range m.Effects {
		out = append(out, domain.AvailableEffect{
			ID: e.ID, Emoticon: e.Emoticon, StaticIconID: e.StaticIcon, EffectStickerID: e.EffectSticker,
			EffectAnimationID: e.EffectAnimation, PremiumRequired: e.PremiumRequired, Order: i,
		})
	}
	return out
}

func readVerified(assets Assets, file, want string) ([]byte, error) {
	data, err := assets.Open(file)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return nil, fmt.Errorf("%s does not match its sha256", file)
	}
	return data, nil
}

// readItem reads one pack file and checks it is what pack.json says: its
// sha256, size and, by content, its type.
func readItem(assets Assets, it Item) ([]byte, error) {
	data, err := readVerified(assets, it.File, it.SHA256)
	if err != nil {
		return nil, fmt.Errorf("document %d: %w", it.DocumentID, err)
	}
	if int64(len(data)) != it.Size {
		return nil, fmt.Errorf("document %d: %s is %d bytes, pack.json says %d", it.DocumentID, it.File, len(data), it.Size)
	}
	if got := sniffMime(data); got != it.Mime && knownMime(it.Mime) {
		return nil, fmt.Errorf("document %d: %s is not %s (its content looks like %s)", it.DocumentID, it.File, it.Mime, got)
	}
	return data, nil
}

func knownMime(m string) bool {
	switch m {
	case MimeWebM, MimeTGS, MimeWebP, MimePNG:
		return true
	}
	return false
}

// sniffMime recognises the sticker file types by their magic bytes.
func sniffMime(data []byte) string {
	switch {
	case len(data) >= 4 && bytes.Equal(data[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}):
		return MimeWebM
	case len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b:
		return MimeTGS
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return MimeWebP
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return MimePNG
	default:
		return "unknown"
	}
}

func sniffImage(data []byte) bool {
	switch {
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return true
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return true
	}
	return false
}

// Verify reads every file of p and checks it: sizes, sha256, content type,
// thumbs, and that the archive holds nothing pack.json does not list (root
// LICENSE/README/NOTICE/ATTRIBUTION texts aside). An uploaded pack is
// verified before it is offered for import.
func Verify(ctx context.Context, p *Pack) error {
	if err := checkSizes(p); err != nil {
		return err
	}
	listed := map[string]bool{ManifestFile: true}
	for _, it := range allItems(p.Manifest) {
		if err := ctx.Err(); err != nil {
			return err
		}
		listed[it.File] = true
		if _, err := readItem(p.Assets, it); err != nil {
			return err
		}
		if it.Thumb != "" {
			listed[it.Thumb] = true
			thumb, err := readVerified(p.Assets, it.Thumb, it.ThumbSHA256)
			if err != nil {
				return fmt.Errorf("document %d: %w", it.DocumentID, err)
			}
			if !sniffImage(thumb) {
				return fmt.Errorf("document %d: thumb %s is not a WebP, JPEG or PNG", it.DocumentID, it.Thumb)
			}
		}
	}
	files, err := p.Assets.List()
	if err != nil {
		return fmt.Errorf("list pack files: %w", err)
	}
	var extra []string
	for _, f := range files {
		if listed[f] || isRootText(f) {
			continue
		}
		extra = append(extra, f)
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		if len(extra) > 5 {
			extra = append(extra[:5], "...")
		}
		return fmt.Errorf("the pack holds files pack.json does not list: %s", strings.Join(extra, ", "))
	}
	return nil
}

func isRootText(f string) bool {
	if strings.Contains(f, "/") {
		return false
	}
	upper := strings.ToUpper(f)
	if !strings.HasSuffix(upper, ".TXT") && !strings.HasSuffix(upper, ".MD") {
		return false
	}
	for _, prefix := range []string{"LICENSE", "ATTRIBUTION", "NOTICE", "README"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return false
}
