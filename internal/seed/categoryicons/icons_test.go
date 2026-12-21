package categoryicons

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"math"
	"strings"
	"testing"

	"telesrv/internal/lottieraster"
)

// svgDigest pins the converted icons. When a drawing changes on purpose,
// bump Revision (clients cache custom emoji by document id) and paste the new
// digest the failing test prints.
const svgDigest = "6d1ae08b4710b3ec3ebf37ccb74953875fced890ab5a5c59c8234ca82d221dfb"

func TestIconsBuild(t *testing.T) {
	icons, err := All()
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	if len(icons) != len(Icons) {
		t.Fatalf("built %d icons, want %d", len(icons), len(Icons))
	}
	h := sha256.New()
	for _, ic := range icons {
		h.Write([]byte(ic.Name))
		h.Write(ic.Lottie)
		if len(ic.TGS) == 0 || len(ic.TGS) > 64<<10 {
			t.Errorf("%s: tgs is %d bytes, want 1..64 KiB (Telegram's sticker limit)", ic.Name, len(ic.TGS))
		}
		zr, err := gzip.NewReader(bytes.NewReader(ic.TGS))
		if err != nil {
			t.Fatalf("%s: gunzip: %v", ic.Name, err)
		}
		unpacked, _ := io.ReadAll(zr)
		if !bytes.Equal(unpacked, ic.Lottie) {
			t.Errorf("%s: tgs does not unpack to the Lottie JSON", ic.Name)
		}
		again, err := Build(ic.Icon)
		if err != nil || !bytes.Equal(again.TGS, ic.TGS) {
			t.Errorf("%s: rebuilding gives different bytes (err %v)", ic.Name, err)
		}
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != svgDigest {
		t.Fatalf("icon drawings changed: bump Revision in icons.go and set svgDigest = %q", got)
	}
}

func TestIconRegistryMatchesSVGFiles(t *testing.T) {
	files, err := fs.Glob(svgFS, "svg/*.svg")
	if err != nil {
		t.Fatal(err)
	}
	onDisk := map[string]bool{}
	for _, f := range files {
		onDisk[strings.TrimSuffix(strings.TrimPrefix(f, "svg/"), ".svg")] = true
	}
	names := map[string]bool{}
	ids := map[int64]string{}
	indexes := map[int64]bool{}
	for _, ic := range Icons {
		if names[ic.Name] {
			t.Errorf("icon %q listed twice", ic.Name)
		}
		names[ic.Name] = true
		if !onDisk[ic.Name] {
			t.Errorf("icon %q has no svg/%s.svg", ic.Name, ic.Name)
		}
		if indexes[ic.Index] || ic.Index <= 0 || ic.Index >= 1000 {
			t.Errorf("icon %q: index %d reused or out of 1..999", ic.Name, ic.Index)
		}
		indexes[ic.Index] = true
		id := ic.DocumentID()
		if other, dup := ids[id]; dup {
			t.Errorf("icons %q and %q share document id %d", ic.Name, other, id)
		}
		ids[id] = ic.Name
		if id <= 9_000_000_000_011 || id >= 10_000_000_000_000 {
			t.Errorf("icon %q: document id %d outside the category-icon range", ic.Name, id)
		}
		if ic.AccessHash() <= 0 {
			t.Errorf("icon %q: access hash %d, want positive", ic.Name, ic.AccessHash())
		}
		if ic.Alt == "" {
			t.Errorf("icon %q has no alt emoji", ic.Name)
		}
		if DocumentID(ic.Name) != id {
			t.Errorf("DocumentID(%q) = %d, want %d", ic.Name, DocumentID(ic.Name), id)
		}
	}
	for name := range onDisk {
		if !names[name] {
			t.Errorf("svg/%s.svg is not in Icons", name)
		}
	}
	if DocumentID("no-such-icon") != 0 {
		t.Errorf("DocumentID of an unknown icon must be 0")
	}
}

// TestLottieFollowsExportConventions checks the rlottie contract the
// clients depend on (see the package doc of lottie.go).
func TestLottieFollowsExportConventions(t *testing.T) {
	icons, err := All()
	if err != nil {
		t.Fatal(err)
	}
	for _, ic := range icons {
		var root map[string]any
		if err := json.Unmarshal(ic.Lottie, &root); err != nil {
			t.Fatalf("%s: %v", ic.Name, err)
		}
		if root["v"] != "5.5.2" || root["w"] != float64(512) || root["h"] != float64(512) {
			t.Errorf("%s: v/w/h = %v/%v/%v, want 5.5.2/512/512", ic.Name, root["v"], root["w"], root["h"])
		}
		if !bytes.HasPrefix(ic.Lottie, []byte(`{"v":"5.5.2","fr":60,"ip":0,"op":60,"w":512,"h":512,`)) {
			t.Errorf("%s: root keys not in export order: %.60s", ic.Name, ic.Lottie)
		}
		layers := root["layers"].([]any)
		if len(layers) != 1 {
			t.Fatalf("%s: %d layers, want 1", ic.Name, len(layers))
		}
		shapes := layers[0].(map[string]any)["shapes"].([]any)
		if len(shapes) == 0 {
			t.Fatalf("%s: no shapes", ic.Name)
		}
		for _, s := range shapes {
			g := s.(map[string]any)
			if g["ty"] != "gr" || g["hd"] != false || g["nm"] == "" {
				t.Errorf("%s: top-level shape %v is not a named visible group", ic.Name, g["ty"])
				continue
			}
			items := g["it"].([]any)
			last := items[len(items)-1].(map[string]any)
			if last["ty"] != "tr" {
				t.Errorf("%s: group %v does not end with a transform", ic.Name, g["nm"])
			}
			paints := 0
			for _, it := range items[:len(items)-1] {
				m := it.(map[string]any)
				switch m["ty"] {
				case "sh":
				case "st", "fl":
					paints++
					c := m["c"].(map[string]any)["k"].([]any)
					if len(c) != 4 {
						t.Errorf("%s: colour %v is not RGBA", ic.Name, c)
					}
				default:
					t.Errorf("%s: unexpected item %v", ic.Name, m["ty"])
				}
				if m["hd"] != false || m["nm"] == nil {
					t.Errorf("%s: item %v lacks hd/nm", ic.Name, m["ty"])
				}
			}
			if paints == 0 {
				t.Errorf("%s: group %v paints nothing", ic.Name, g["nm"])
			}
		}
		for ty, prefix := range map[string]string{
			`"ty":"gr"`: `{"ty":"gr","it":`,
			`"ty":"st"`: `{"ty":"st","c":`,
			`"ty":"fl"`: `{"ty":"fl","c":`,
			`"ty":"tr"`: `{"ty":"tr","p":`,
			`"ty":"sh"`: `{"ind":`,
		} {
			all := bytes.Count(ic.Lottie, []byte(ty))
			ordered := bytes.Count(ic.Lottie, []byte(prefix))
			if ty == `"ty":"sh"` {
				ordered = bytes.Count(ic.Lottie, []byte(`,"ty":"sh","ix":`))
			}
			if all != ordered {
				t.Errorf("%s: %d of %d %s items not in export key order", ic.Name, all-ordered, all, ty)
			}
		}
	}
}

// TestIconsRenderInsideTheirFrame draws each icon and checks it is visible,
// stays clear of the frame edge and sits near the centre, like the rest of
// the strip.
func TestIconsRenderInsideTheirFrame(t *testing.T) {
	icons, err := All()
	if err != nil {
		t.Fatal(err)
	}
	const size = 96
	for _, ic := range icons {
		img, err := lottieraster.Render(ic.Lottie, size)
		if err != nil {
			t.Fatalf("%s: render: %v", ic.Name, err)
		}
		minX, minY, maxX, maxY, n := size, size, -1, -1, 0
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				if img.NRGBAAt(x, y).A > 32 {
					n++
					minX, minY = min(minX, x), min(minY, y)
					maxX, maxY = max(maxX, x), max(maxY, y)
				}
			}
		}
		if n < size*size/40 {
			t.Errorf("%s: only %d visible pixels", ic.Name, n)
			continue
		}
		if minX < 2 || minY < 2 || maxX > size-3 || maxY > size-3 {
			t.Errorf("%s: drawing touches the frame edge (%d,%d)-(%d,%d)", ic.Name, minX, minY, maxX, maxY)
		}
		cx, cy := float64(minX+maxX)/2, float64(minY+maxY)/2
		if math.Abs(cx-size/2) > size*0.08 || math.Abs(cy-size/2) > size*0.08 {
			t.Errorf("%s: drawing centred at (%.0f,%.0f), want near (%d,%d)", ic.Name, cx, cy, size/2, size/2)
		}
	}
}

func TestParsePathCommands(t *testing.T) {
	paths, err := parsePathData("M2 2h4v4H2z m10 0 l2 2 L14 4 Q16 2 18 4 T22 4 M2 12a3 3 0 1 0 6 0 C8 14 10 14 10 12 S12 10 14 12")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 3 {
		t.Fatalf("subpaths = %d, want 3", len(paths))
	}
	sq := paths[0]
	if !sq.Closed || len(sq.Nodes) != 4 {
		t.Fatalf("square = %d nodes closed=%v, want 4 closed (the explicit return to start folded)", len(sq.Nodes), sq.Closed)
	}
	if !sq.Nodes[2].V.near(point{6, 6}) {
		t.Errorf("square corner = %v, want (6,6)", sq.Nodes[2].V)
	}
	// "m10 0" after Z is relative to the closed subpath's start (2,2).
	if got := paths[1].Nodes[0].V; !got.near(point{12, 2}) {
		t.Errorf("relative move after Z starts at %v, want (12,2)", got)
	}
	last := paths[1].Nodes[len(paths[1].Nodes)-1].V
	if !last.near(point{22, 4}) {
		t.Errorf("T ends at %v, want (22,4)", last)
	}
	arc := paths[2]
	// A half circle from (2,12) to (8,12) passing below (sweep 0 = counter-clockwise in y-down).
	mid := arc.Nodes[1].V
	if math.Abs(mid.X-5) > 1e-6 || math.Abs(mid.Y-15) > 1e-6 {
		t.Errorf("arc midpoint = %v, want (5,15)", mid)
	}
}

func TestParseSVGRejectsUnsupported(t *testing.T) {
	for name, src := range map[string]string{
		"style":   `<svg viewBox="0 0 24 24"><path style="fill:red" d="M0 0L1 1"/></svg>`,
		"image":   `<svg viewBox="0 0 24 24"><image href="x.png"/></svg>`,
		"skew":    `<svg viewBox="0 0 24 24" stroke="currentColor" fill="none"><g transform="scale(1 2)"><path d="M0 0L1 1"/></g></svg>`,
		"viewBox": `<svg viewBox="2 2 24 24"><path d="M0 0L1 1"/></svg>`,
		"empty":   `<svg viewBox="0 0 24 24"></svg>`,
	} {
		if _, err := parseSVG([]byte(src)); err == nil {
			t.Errorf("%s: parsed without error", name)
		}
	}
}
