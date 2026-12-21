// Package categoryicons holds OwpenGram's own category icons for the emoji,
// sticker, GIF, emoji-status and profile-photo pickers (the strips that
// messages.getEmojiGroups, getEmojiStickerGroups, getEmojiStatusGroups and
// getEmojiProfilePhotoGroups describe), and turns them into the custom-emoji
// documents the clients draw.
//
// Each icon is a hand-drawn single-colour line SVG on a 24x24 grid in svg/
// (round caps and joins, stroke 1.75, ~2px padding). At start the server
// converts every SVG into a static Lottie animation (.tgs) and seeds it as a
// custom emoji with text_color set, so the clients tint it with the theme's
// icon colour exactly as they do Telegram's own category icons.
//
// Editing an icon: change its SVG, bump Revision and update svgDigest in
// icons_test.go (the test prints the new value). Clients cache custom emoji
// by document id, so a changed drawing needs new ids to reach them; the ids
// derive from Revision. To preview, run
// `go run ./cmd/categoryicons -out DIR` and scripts/category-icons/preview.py.
package categoryicons

import (
	"embed"
	"fmt"
	"hash/fnv"
	"sync"
)

//go:embed svg/*.svg
var svgFS embed.FS

// Revision is part of every icon's document id. Bump it whenever a drawing
// changes so the clients fetch the new documents.
const Revision = 1

// documentIDBase keeps the ids far below real Telegram document ids (19
// digits) and clear of the first-generation icon shadows (9000000000001..11).
const documentIDBase int64 = 9_000_000_000_000

// Icon is one category icon. Index is its fixed slot; never reuse or reorder
// slots, append new icons at the end.
type Icon struct {
	Name  string // svg/<Name>.svg and the catalog's "icon" key
	Index int64
	Alt   string // the emoji the custom-emoji document stands for
}

// Icons lists every icon.
var Icons = []Icon{
	{Name: "love", Index: 1, Alt: "❤"},
	{Name: "approval", Index: 2, Alt: "👍"},
	{Name: "disapproval", Index: 3, Alt: "👎"},
	{Name: "cheers", Index: 4, Alt: "🎉"},
	{Name: "laughter", Index: 5, Alt: "😄"},
	{Name: "astonishment", Index: 6, Alt: "😮"},
	{Name: "sadness", Index: 7, Alt: "😔"},
	{Name: "anger", Index: 8, Alt: "😠"},
	{Name: "neutral", Index: 9, Alt: "😐"},
	{Name: "doubt", Index: 10, Alt: "🤔"},
	{Name: "silly", Index: 11, Alt: "😜"},
	{Name: "greeting", Index: 12, Alt: "👋"},
	{Name: "premium", Index: 13, Alt: "⭐"},
	{Name: "busy", Index: 14, Alt: "⛔"},
	{Name: "work", Index: 15, Alt: "💼"},
	{Name: "food", Index: 16, Alt: "🍔"},
	{Name: "bath", Index: 17, Alt: "🛁"},
	{Name: "sleep", Index: 18, Alt: "💤"},
	{Name: "vacation", Index: 19, Alt: "⛱"},
	{Name: "sport", Index: 20, Alt: "⚽"},
	{Name: "home", Index: 21, Alt: "🏠"},
	{Name: "people", Index: 22, Alt: "👤"},
	{Name: "animals", Index: 23, Alt: "🐱"},
	{Name: "objects", Index: 24, Alt: "💡"},
	{Name: "flags", Index: 25, Alt: "🏳"},
}

// DocumentID is the custom-emoji document id of an icon.
func (ic Icon) DocumentID() int64 {
	return documentIDBase + Revision*1000 + ic.Index
}

// AccessHash is the document's fixed access hash.
func (ic Icon) AccessHash() int64 {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "owpengram-category-icon:%s:%d", ic.Name, Revision)
	return int64(h.Sum64() & 0x7fffffffffffffff)
}

// ByName finds an icon.
func ByName(name string) (Icon, bool) {
	for _, ic := range Icons {
		if ic.Name == name {
			return ic, true
		}
	}
	return Icon{}, false
}

// DocumentID returns the document id of the named icon, 0 if there is none.
func DocumentID(name string) int64 {
	if ic, ok := ByName(name); ok {
		return ic.DocumentID()
	}
	return 0
}

// SVG returns an icon's source.
func SVG(name string) ([]byte, error) {
	return svgFS.ReadFile("svg/" + name + ".svg")
}

// Built is an icon converted for the clients.
type Built struct {
	Icon
	Lottie []byte // Lottie JSON
	TGS    []byte // gzipped Lottie, the document's bytes
}

var (
	buildOnce sync.Once
	built     []Built
	buildErr  error
)

// All converts every icon (once per process).
func All() ([]Built, error) {
	buildOnce.Do(func() {
		built, buildErr = buildAll()
	})
	return built, buildErr
}

func buildAll() ([]Built, error) {
	out := make([]Built, 0, len(Icons))
	for _, ic := range Icons {
		b, err := Build(ic)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// Build converts one icon.
func Build(ic Icon) (Built, error) {
	src, err := SVG(ic.Name)
	if err != nil {
		return Built{}, fmt.Errorf("category icon %s: %w", ic.Name, err)
	}
	parsed, err := parseSVG(src)
	if err != nil {
		return Built{}, fmt.Errorf("category icon %s: %w", ic.Name, err)
	}
	lottie, err := lottieJSON(ic.Name, parsed)
	if err != nil {
		return Built{}, fmt.Errorf("category icon %s: %w", ic.Name, err)
	}
	tgs, err := gzipTGS(lottie)
	if err != nil {
		return Built{}, fmt.Errorf("category icon %s: %w", ic.Name, err)
	}
	return Built{Icon: ic, Lottie: lottie, TGS: tgs}, nil
}
