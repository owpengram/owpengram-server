// Package stickerpack implements sticker and custom emoji packs: a pack.json
// manifest plus the sticker files it lists, imported into sticker sets with
// pinned set ids and document ids. Three kinds exist: "stickers" and "emoji"
// packs (our own sets, installed by an admin's choice) and the one "system"
// pack (the Telegram system sets clients ask for by constructor -- animated
// emoji, dice, status pack, ... -- plus the available reactions and message
// effects).
//
// Packs are versioned like GIF packs (internal/app/gifpack). The server
// remembers which version of each pack it imported (sticker_packs); an
// unchanged pack is skipped on restart, a newer version upgrades its sets in
// place (same set ids, same document ids, new items added, removed ones
// leave the set), an older one is ignored. Documents are never deleted.
//
// The format is specified in FORMAT.md of the owpengram-stickerpacks and
// owpengram-emojipacks repositories and summarised in docs/sticker-packs.md.
package stickerpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// FormatVersion is the only manifest "format" this server reads.
const FormatVersion = 1

// ManifestFile is the manifest's name at the root of a pack.
const ManifestFile = "pack.json"

// maxManifestBytes bounds pack.json itself (the system pack's is ~3 MB).
const maxManifestBytes = 32 << 20

// Pack kinds.
const (
	KindStickers = "stickers"
	KindEmoji    = "emoji"
	KindSystem   = "system"
)

// Set types.
const (
	TypeStickers = "stickers"
	TypeMasks    = "masks"
	TypeEmoji    = "emoji"
)

// Set formats.
const (
	FormatVideo    = "video"
	FormatAnimated = "animated"
	FormatStatic   = "static"
)

const (
	MimeWebM = "video/webm"
	MimeTGS  = "application/x-tgsticker"
	MimeWebP = "image/webp"
	MimePNG  = "image/png"
)

const (
	maxSets            = 200
	maxStickerItems    = 120
	maxEmojiItems      = 200
	maxSystemItems     = 2000
	maxItemEmoji       = 20
	maxKeywords        = 20
	maxKeywordLen      = 32
	maxTitleBytes      = 64
	maxNameBytes       = 64
	maxItemNameBytes   = 128
	maxDescription     = 512
	maxLicenseNote     = 1024
	defaultFeaturedOrd = 1000
	maxFeaturedOrder   = 100000

	// MaxThumbBytes is the largest item thumb: it is inlined in the document.
	MaxThumbBytes = 32 << 10
	// maxLooseDocumentBytes caps a system pack's loose documents.
	maxLooseDocumentBytes = 512 << 10
)

// Manifest is a parsed pack.json.
type Manifest struct {
	Format      int        `json:"format"`
	PackID      string     `json:"pack_id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	Version     int        `json:"version"`
	Author      string     `json:"author,omitempty"`
	Description string     `json:"description,omitempty"`
	License     string     `json:"license"`
	LicenseNote string     `json:"license_note,omitempty"`
	Homepage    string     `json:"homepage,omitempty"`
	Sets        []Set      `json:"-"`
	Documents   []Item     `json:"documents,omitempty"`
	Reactions   []Reaction `json:"reactions,omitempty"`
	Effects     []Effect   `json:"effects,omitempty"`

	// sha256 is the hex digest of the raw pack.json bytes.
	sha256 string
}

// SHA256 is the hex digest of the raw pack.json this manifest was parsed from.
func (m Manifest) SHA256() string { return m.sha256 }

// ItemCount is the number of documents the pack carries (set items plus
// loose documents).
func (m Manifest) ItemCount() int {
	n := len(m.Documents)
	for _, s := range m.Sets {
		n += len(s.Items)
	}
	return n
}

// Set is one sticker set of a pack.
type Set struct {
	ID                 int64  `json:"id"`
	AccessHash         int64  `json:"access_hash"`
	ShortName          string `json:"short_name"`
	Title              string `json:"title"`
	Type               string `json:"type"`
	Format             string `json:"format"`
	Official           bool   `json:"official,omitempty"`
	Free               *bool  `json:"free,omitempty"`
	TextColor          bool   `json:"text_color,omitempty"`
	Featured           bool   `json:"featured,omitempty"`
	FeaturedOrder      *int   `json:"featured_order,omitempty"`
	InstalledByDefault bool   `json:"installed_by_default,omitempty"`
	ThumbDocumentID    int64  `json:"thumb_document_id,omitempty"`
	SystemKey          string `json:"system_key,omitempty"`
	Items              []Item `json:"items"`

	// Hash is the set hash clients use to refetch it: computed from the
	// set's raw JSON bytes, so any change to the set changes it.
	Hash int `json:"-"`
}

// IsFree reports documentAttributeCustomEmoji.free (default true).
func (s Set) IsFree() bool { return s.Free == nil || *s.Free }

// Order is the set's Trending position (featured_order, default 1000).
func (s Set) Order() int {
	if s.FeaturedOrder == nil {
		return defaultFeaturedOrd
	}
	return *s.FeaturedOrder
}

// ThumbID is the document used as the set's thumbnail.
func (s Set) ThumbID() int64 {
	if s.ThumbDocumentID != 0 {
		return s.ThumbDocumentID
	}
	if len(s.Items) > 0 {
		return s.Items[0].DocumentID
	}
	return 0
}

// MaskCoords is where a mask sits on a face.
type MaskCoords struct {
	N    int     `json:"n"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// Item is one document of a pack: a sticker / custom emoji of a set, or a
// system pack's loose document.
type Item struct {
	DocumentID  int64       `json:"document_id"`
	AccessHash  int64       `json:"access_hash"`
	Name        string      `json:"name,omitempty"`
	File        string      `json:"file"`
	SHA256      string      `json:"sha256"`
	Size        int64       `json:"size"`
	Mime        string      `json:"mime"`
	Width       int         `json:"width,omitempty"`
	Height      int         `json:"height,omitempty"`
	Duration    float64     `json:"duration,omitempty"`
	Emoji       []string    `json:"emoji,omitempty"`
	Alt         string      `json:"alt,omitempty"`
	Keywords    []string    `json:"keywords,omitempty"`
	Thumb       string      `json:"thumb,omitempty"`
	ThumbSHA256 string      `json:"thumb_sha256,omitempty"`
	Date        string      `json:"date,omitempty"`
	MaskCoords  *MaskCoords `json:"mask_coords,omitempty"`
	// System pack only: verbatim document attributes / inline thumbs in the
	// old seed JSON shape, and the exported file reference.
	Attributes    *[]json.RawMessage `json:"attributes,omitempty"`
	InlineThumbs  []json.RawMessage  `json:"inline_thumbs,omitempty"`
	FileReference string             `json:"file_reference,omitempty"`
}

// DateUnix is the item's pinned date (0 = import time).
func (it Item) DateUnix() int {
	if it.Date == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, it.Date)
	if err != nil {
		return 0
	}
	return int(t.Unix())
}

// AltText is the item's alt text (default its first emoji).
func (it Item) AltText() string {
	if it.Alt != "" {
		return it.Alt
	}
	if len(it.Emoji) > 0 {
		return it.Emoji[0]
	}
	return ""
}

// Reaction is one messages.getAvailableReactions entry of the system pack.
type Reaction struct {
	Reaction          string `json:"reaction"`
	Title             string `json:"title"`
	Inactive          bool   `json:"inactive,omitempty"`
	Premium           bool   `json:"premium,omitempty"`
	StaticIcon        int64  `json:"static_icon"`
	AppearAnimation   int64  `json:"appear_animation"`
	SelectAnimation   int64  `json:"select_animation"`
	ActivateAnimation int64  `json:"activate_animation"`
	EffectAnimation   int64  `json:"effect_animation"`
	AroundAnimation   int64  `json:"around_animation,omitempty"`
	CenterIcon        int64  `json:"center_icon,omitempty"`
}

// Effect is one messages.getAvailableEffects entry of the system pack.
type Effect struct {
	ID              int64  `json:"id"`
	Emoticon        string `json:"emoticon"`
	StaticIcon      int64  `json:"static_icon,omitempty"`
	EffectSticker   int64  `json:"effect_sticker"`
	EffectAnimation int64  `json:"effect_animation,omitempty"`
	PremiumRequired bool   `json:"premium_required,omitempty"`
}

// systemKeys are the constructors a system set may serve.
var systemKeys = map[string]bool{
	"animated_emoji":            true,
	"animated_emoji_animations": true,
	"emoji_generic_animations":  true,
	"premium_gifts":             true,
	"ton_gifts":                 true,
	"emoji_default_statuses":    true,
	"emoji_default_topic_icons": true,
	"dice:\U0001f3b2":           true, // 🎲
	"dice:\U0001f3af":           true, // 🎯
	"dice:\U0001f3c0":           true, // 🏀
	"dice:⚽":                    true,
	"dice:\U0001f3b3":           true, // 🎳
	"dice:\U0001f3b0":           true, // 🎰
}

var (
	idPattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	sha256Pattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	shortNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{4,31}$`)
	hexPattern       = regexp.MustCompile(`^([0-9a-fA-F]{2})*$`)
)

// rawManifest is pack.json with the sets kept raw: a set's hash is computed
// from its bytes.
type rawManifest struct {
	Manifest
	RawSets []json.RawMessage `json:"sets"`
}

func strictDecode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("unexpected data after the JSON value")
	}
	return nil
}

// ParseManifest decodes and validates a pack.json: everything that can be
// checked without the files (ids, kinds, paths, digests, sizes, the
// per-format limits, references). File contents are verified on import.
func ParseManifest(data []byte) (Manifest, error) {
	if len(data) > maxManifestBytes {
		return Manifest{}, fmt.Errorf("pack.json exceeds %d bytes", maxManifestBytes)
	}
	var raw rawManifest
	if err := strictDecode(data, &raw); err != nil {
		return Manifest{}, fmt.Errorf("parse pack.json: %w", err)
	}
	m := raw.Manifest
	if m.Format != FormatVersion {
		return Manifest{}, fmt.Errorf("pack.json: format %d is not supported (want %d)", m.Format, FormatVersion)
	}
	if !idPattern.MatchString(m.PackID) {
		return Manifest{}, fmt.Errorf("pack.json: pack_id %q must be 1-64 chars of a-z, 0-9, '-', '_'", m.PackID)
	}
	where := "pack " + m.PackID
	switch m.Kind {
	case KindStickers, KindEmoji, KindSystem:
	default:
		return Manifest{}, fmt.Errorf("%s: kind %q must be stickers, emoji or system", where, m.Kind)
	}
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > maxNameBytes {
		return Manifest{}, fmt.Errorf("%s: name must be 1-%d bytes", where, maxNameBytes)
	}
	if m.Version < 1 {
		return Manifest{}, fmt.Errorf("%s: version must be >= 1", where)
	}
	if len(m.Description) > maxDescription {
		return Manifest{}, fmt.Errorf("%s: description is over %d bytes", where, maxDescription)
	}
	if strings.TrimSpace(m.License) == "" {
		return Manifest{}, fmt.Errorf("%s: license is required", where)
	}
	if len(m.LicenseNote) > maxLicenseNote {
		return Manifest{}, fmt.Errorf("%s: license_note is over %d bytes", where, maxLicenseNote)
	}
	if m.Kind != KindSystem && (len(m.Documents) > 0 || len(m.Reactions) > 0 || len(m.Effects) > 0) {
		return Manifest{}, fmt.Errorf("%s: documents, reactions and effects belong to the system pack only", where)
	}
	if len(raw.RawSets) > maxSets {
		return Manifest{}, fmt.Errorf("%s: %d sets exceed the limit of %d", where, len(raw.RawSets), maxSets)
	}
	if len(raw.RawSets) == 0 && m.Kind != KindSystem {
		return Manifest{}, fmt.Errorf("%s: at least one set is required", where)
	}

	v := validator{m: &m, docs: map[int64]string{}, files: map[string]string{}}
	setIDs := map[int64]bool{}
	shortNames := map[string]bool{}
	systemKeysSeen := map[string]bool{}
	m.Sets = make([]Set, 0, len(raw.RawSets))
	for i, rs := range raw.RawSets {
		var s Set
		if err := strictDecode(rs, &s); err != nil {
			return Manifest{}, fmt.Errorf("%s: sets[%d]: %w", where, i, err)
		}
		sum := sha256.Sum256(rs)
		s.Hash = int(int32(binary.BigEndian.Uint32(sum[:4])))
		if err := v.set(i, &s, setIDs, shortNames, systemKeysSeen); err != nil {
			return Manifest{}, err
		}
		m.Sets = append(m.Sets, s)
	}
	for i := range m.Documents {
		d := &m.Documents[i]
		dw := fmt.Sprintf("%s: documents[%d]", where, i)
		if len(d.Emoji) > 0 || d.Alt != "" || len(d.Keywords) > 0 || d.MaskCoords != nil {
			return Manifest{}, fmt.Errorf("%s: a loose document has no emoji, alt, keywords or mask_coords", dw)
		}
		if err := v.item(dw, d, "", "", true); err != nil {
			return Manifest{}, err
		}
	}
	for i, r := range m.Reactions {
		rw := fmt.Sprintf("%s: reactions[%d]", where, i)
		if strings.TrimSpace(r.Reaction) == "" {
			return Manifest{}, fmt.Errorf("%s: reaction is required", rw)
		}
		for _, ref := range []struct {
			name     string
			id       int64
			required bool
		}{
			{"static_icon", r.StaticIcon, true}, {"appear_animation", r.AppearAnimation, true},
			{"select_animation", r.SelectAnimation, true}, {"activate_animation", r.ActivateAnimation, true},
			{"effect_animation", r.EffectAnimation, true}, {"around_animation", r.AroundAnimation, false},
			{"center_icon", r.CenterIcon, false},
		} {
			if err := v.ref(rw, ref.name, ref.id, ref.required); err != nil {
				return Manifest{}, err
			}
		}
	}
	effectIDs := map[int64]bool{}
	for i, e := range m.Effects {
		ew := fmt.Sprintf("%s: effects[%d]", where, i)
		if e.ID <= 0 || effectIDs[e.ID] {
			return Manifest{}, fmt.Errorf("%s: id must be a unique positive int64", ew)
		}
		effectIDs[e.ID] = true
		if err := v.ref(ew, "effect_sticker", e.EffectSticker, true); err != nil {
			return Manifest{}, err
		}
		if err := v.ref(ew, "static_icon", e.StaticIcon, false); err != nil {
			return Manifest{}, err
		}
		if err := v.ref(ew, "effect_animation", e.EffectAnimation, false); err != nil {
			return Manifest{}, err
		}
	}
	sum := sha256.Sum256(data)
	m.sha256 = hex.EncodeToString(sum[:])
	return m, nil
}

type validator struct {
	m *Manifest
	// docs: document id -> where it is listed; files: path -> who lists it.
	docs  map[int64]string
	files map[string]string
}

func (v *validator) ref(where, field string, id int64, required bool) error {
	if id == 0 {
		if required {
			return fmt.Errorf("%s: %s is required", where, field)
		}
		return nil
	}
	if _, ok := v.docs[id]; !ok {
		return fmt.Errorf("%s: %s %d is not a document of the pack", where, field, id)
	}
	return nil
}

func (v *validator) set(i int, s *Set, ids map[int64]bool, shortNames, keys map[string]bool) error {
	m := v.m
	where := fmt.Sprintf("pack %s: sets[%d]", m.PackID, i)
	if s.ID <= 0 || ids[s.ID] {
		return fmt.Errorf("%s: id must be a unique positive int64", where)
	}
	ids[s.ID] = true
	if !validShortName(s.ShortName) {
		return fmt.Errorf("%s: short_name %q must be 5-32 chars of A-Z, a-z, 0-9, '_', start with a letter, no '__', not end with '_'", where, s.ShortName)
	}
	lower := strings.ToLower(s.ShortName)
	if shortNames[lower] {
		return fmt.Errorf("%s: short_name %q is used twice", where, s.ShortName)
	}
	shortNames[lower] = true
	where = fmt.Sprintf("pack %s: set %s", m.PackID, s.ShortName)
	if strings.TrimSpace(s.Title) == "" || len(s.Title) > maxTitleBytes {
		return fmt.Errorf("%s: title must be 1-%d bytes", where, maxTitleBytes)
	}
	switch {
	case m.Kind == KindStickers && (s.Type == TypeStickers || s.Type == TypeMasks):
	case m.Kind == KindEmoji && s.Type == TypeEmoji:
	case m.Kind == KindSystem && (s.Type == TypeStickers || s.Type == TypeMasks || s.Type == TypeEmoji):
	default:
		return fmt.Errorf("%s: type %q does not fit a %s pack", where, s.Type, m.Kind)
	}
	switch s.Format {
	case FormatVideo, FormatAnimated, FormatStatic:
	default:
		return fmt.Errorf("%s: format %q must be video, animated or static", where, s.Format)
	}
	if s.FeaturedOrder != nil && (*s.FeaturedOrder < -maxFeaturedOrder || *s.FeaturedOrder > maxFeaturedOrder) {
		return fmt.Errorf("%s: featured_order must be within -%d..%d", where, maxFeaturedOrder, maxFeaturedOrder)
	}
	if s.Type != TypeEmoji && (s.Free != nil || s.TextColor) {
		return fmt.Errorf("%s: free and text_color are for emoji sets only", where)
	}
	if s.SystemKey != "" {
		if m.Kind != KindSystem {
			return fmt.Errorf("%s: system_key belongs to the system pack only", where)
		}
		if !systemKeys[s.SystemKey] {
			return fmt.Errorf("%s: system_key %q is not known", where, s.SystemKey)
		}
		if keys[s.SystemKey] {
			return fmt.Errorf("%s: system_key %q is used twice", where, s.SystemKey)
		}
		keys[s.SystemKey] = true
		if s.Featured {
			return fmt.Errorf("%s: a system set is never featured", where)
		}
	}
	limit := maxStickerItems
	switch {
	case s.SystemKey != "":
		limit = maxSystemItems
	case s.Type == TypeEmoji:
		limit = maxEmojiItems
	}
	if len(s.Items) == 0 || len(s.Items) > limit {
		return fmt.Errorf("%s: %d items, want 1-%d", where, len(s.Items), limit)
	}
	contents := map[string]int64{}
	for j := range s.Items {
		it := &s.Items[j]
		iw := fmt.Sprintf("%s: items[%d]", where, j)
		if len(it.Emoji) == 0 || len(it.Emoji) > maxItemEmoji {
			return fmt.Errorf("%s: 1-%d emoji are required", iw, maxItemEmoji)
		}
		for _, e := range it.Emoji {
			if strings.TrimSpace(e) == "" || len(e) > 32 {
				return fmt.Errorf("%s: emoji %q is invalid", iw, e)
			}
		}
		if len(it.Keywords) > maxKeywords {
			return fmt.Errorf("%s: more than %d keywords", iw, maxKeywords)
		}
		for _, k := range it.Keywords {
			if k == "" || utf8.RuneCountInString(k) > maxKeywordLen || k != strings.ToLower(k) {
				return fmt.Errorf("%s: keyword %q must be 1-%d lower-case chars", iw, k, maxKeywordLen)
			}
		}
		if it.MaskCoords != nil && s.Type != TypeMasks {
			return fmt.Errorf("%s: mask_coords is for mask sets only", iw)
		}
		if it.MaskCoords != nil && (it.MaskCoords.N < 0 || it.MaskCoords.N > 3) {
			return fmt.Errorf("%s: mask_coords.n must be 0-3", iw)
		}
		if err := v.item(iw, it, s.Type, s.Format, m.Kind == KindSystem); err != nil {
			return err
		}
		// The same picture twice in one set is a packaging mistake in an
		// ordinary pack; Telegram's own system sets do carry a few (two emoji
		// sharing one animation), so the system pack may.
		if other, dup := contents[it.SHA256]; dup && m.Kind != KindSystem {
			return fmt.Errorf("%s: same file content as document %d", iw, other)
		}
		contents[it.SHA256] = it.DocumentID
	}
	if s.ThumbDocumentID != 0 {
		found := false
		for _, it := range s.Items {
			found = found || it.DocumentID == s.ThumbDocumentID
		}
		if !found {
			return fmt.Errorf("%s: thumb_document_id %d is not an item of the set", where, s.ThumbDocumentID)
		}
	}
	return nil
}

// item checks one document. setType/format are empty for a loose document.
func (v *validator) item(where string, it *Item, setType, format string, system bool) error {
	if it.DocumentID <= 0 {
		return fmt.Errorf("%s: document_id must be a positive int64", where)
	}
	if prev, dup := v.docs[it.DocumentID]; dup {
		return fmt.Errorf("%s: document_id %d is already listed (%s)", where, it.DocumentID, prev)
	}
	v.docs[it.DocumentID] = where
	where = fmt.Sprintf("%s (document %d)", where, it.DocumentID)
	if len(it.Name) > maxItemNameBytes {
		return fmt.Errorf("%s: name is over %d bytes", where, maxItemNameBytes)
	}
	file, err := v.path(where, it.File)
	if err != nil {
		return err
	}
	it.File = file
	if !sha256Pattern.MatchString(it.SHA256) {
		return fmt.Errorf("%s: sha256 must be 64 lowercase hex characters", where)
	}
	if it.Size <= 0 {
		return fmt.Errorf("%s: size must be > 0", where)
	}
	if !system && (it.Attributes != nil || len(it.InlineThumbs) > 0 || it.FileReference != "") {
		return fmt.Errorf("%s: attributes, inline_thumbs and file_reference belong to the system pack only", where)
	}
	if it.FileReference != "" && !hexPattern.MatchString(it.FileReference) {
		return fmt.Errorf("%s: file_reference must be hex", where)
	}
	if it.Date != "" {
		if _, err := time.Parse(time.RFC3339, it.Date); err != nil {
			return fmt.Errorf("%s: date %q is not RFC 3339", where, it.Date)
		}
	}
	if it.Thumb != "" {
		thumb, err := v.path(where, it.Thumb)
		if err != nil {
			return err
		}
		it.Thumb = thumb
		if !sha256Pattern.MatchString(it.ThumbSHA256) {
			return fmt.Errorf("%s: thumb_sha256 must be 64 lowercase hex characters", where)
		}
	} else if it.ThumbSHA256 != "" {
		return fmt.Errorf("%s: thumb_sha256 without thumb", where)
	}
	if format == "" { // loose document (system pack)
		if it.Size > maxLooseDocumentBytes {
			return fmt.Errorf("%s: %d bytes, over the %d KB limit for a loose document", where, it.Size, maxLooseDocumentBytes>>10)
		}
		if strings.TrimSpace(it.Mime) == "" {
			return fmt.Errorf("%s: mime is required", where)
		}
		return v.dimensions(where, it, it.Mime)
	}
	wantMime := map[string][]string{
		FormatVideo:    {MimeWebM},
		FormatAnimated: {MimeTGS},
		FormatStatic:   {MimeWebP, MimePNG},
	}[format]
	okMime := false
	for _, m := range wantMime {
		okMime = okMime || it.Mime == m
	}
	if !okMime {
		return fmt.Errorf("%s: mime %q does not fit a %s set (want %s)", where, it.Mime, format, strings.Join(wantMime, " or "))
	}
	if limit := sizeLimit(setType, format); it.Size > limit {
		return fmt.Errorf("%s: %d bytes, over the %d KB limit for a %s %s file: %w", where, it.Size, limit>>10, setType, format, ErrFileTooLarge)
	}
	if err := v.dimensions(where, it, it.Mime); err != nil {
		return err
	}
	if system {
		return nil // Telegram's own assets: no pixel / duration rules
	}
	switch {
	case setType == TypeEmoji && format != FormatAnimated:
		if it.Width != 100 || it.Height != 100 {
			return fmt.Errorf("%s: an emoji is %dx%d, want 100x100", where, it.Width, it.Height)
		}
	case setType == TypeEmoji:
		if !(it.Width == 512 && it.Height == 512) && !(it.Width == 100 && it.Height == 100) {
			return fmt.Errorf("%s: an animated emoji is %dx%d, want 512x512 or 100x100", where, it.Width, it.Height)
		}
	case format == FormatAnimated:
		if it.Width != 512 || it.Height != 512 {
			return fmt.Errorf("%s: an animated sticker is %dx%d, want 512x512", where, it.Width, it.Height)
		}
	default:
		if !(it.Width == 512 && it.Height <= 512) && !(it.Height == 512 && it.Width <= 512) {
			return fmt.Errorf("%s: a sticker is %dx%d, want one side 512 and the other at most 512", where, it.Width, it.Height)
		}
	}
	if format == FormatVideo && it.Duration > 3.0001 {
		return fmt.Errorf("%s: %.2f s, over the 3 s limit", where, it.Duration)
	}
	return nil
}

func (v *validator) dimensions(where string, it *Item, mime string) error {
	switch mime {
	case MimeWebM:
		if it.Duration <= 0 {
			return fmt.Errorf("%s: duration must be > 0 for a WebM", where)
		}
		fallthrough
	case MimeTGS, MimeWebP, MimePNG:
		if it.Width <= 0 || it.Height <= 0 || it.Width > 4096 || it.Height > 4096 {
			return fmt.Errorf("%s: width and height must be 1-4096", where)
		}
	}
	return nil
}

func (v *validator) path(where, p string) (string, error) {
	clean, err := cleanAssetPath(p)
	if err != nil {
		return "", fmt.Errorf("%s: %w", where, err)
	}
	if clean == ManifestFile {
		return "", fmt.Errorf("%s: %q is the manifest", where, p)
	}
	if prev, dup := v.files[clean]; dup {
		return "", fmt.Errorf("%s: file %q is already listed (%s)", where, clean, prev)
	}
	v.files[clean] = where
	return clean, nil
}

// sizeLimit is the largest file of a set type / format (FORMAT.md section 5).
func sizeLimit(setType, format string) int64 {
	switch {
	case setType == TypeEmoji && format == FormatStatic:
		return 128 << 10
	case setType == TypeEmoji:
		return 64 << 10
	case format == FormatVideo:
		return 256 << 10
	case format == FormatAnimated:
		return 64 << 10
	default:
		return 512 << 10
	}
}

func validShortName(s string) bool {
	return shortNamePattern.MatchString(s) && !strings.Contains(s, "__") && !strings.HasSuffix(s, "_")
}

// cleanAssetPath normalises a pack-relative path and refuses anything that
// could escape the pack (absolute paths, "..", backslashes, drive letters).
func cleanAssetPath(p string) (string, error) {
	if strings.TrimSpace(p) != p || p == "" {
		return "", fmt.Errorf("file %q is not a valid path", p)
	}
	if strings.Contains(p, "\\") || strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
		return "", fmt.Errorf("file %q must be a relative forward-slash path", p)
	}
	clean := path.Clean(p)
	if clean != p || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("file %q escapes the pack or is not a clean path", p)
	}
	return clean, nil
}
