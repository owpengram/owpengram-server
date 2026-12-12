package files

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"telesrv/internal/maptiles"
)

// osmTestUpstream serves a 256px PNG per tile, colored by its coordinates.
func osmTestUpstream(t *testing.T, fail *atomic.Bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail != nil && fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".png"), "/")
		var n [3]int
		for i := range parts {
			n[i], _ = strconv.Atoi(parts[i])
		}
		img := image.NewRGBA(image.Rect(0, 0, 256, 256))
		c := color.RGBA{R: uint8(n[1] * 37), G: uint8(n[2] * 59), B: uint8(n[0] * 11), A: 255}
		for y := 0; y < 256; y++ {
			for x := 0; x < 256; x++ {
				img.SetRGBA(x, y, c)
			}
		}
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, img)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newOSMPreviewService(t *testing.T, upstreamURL string, extra ...Option) *Service {
	t.Helper()
	dir := t.TempDir()
	src, err := maptiles.NewSource(maptiles.Config{
		Upstream: upstreamURL + "/{z}/{x}/{y}.png",
		CacheDir: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	opts := append([]Option{WithOSMMapPreviews(src, dir, maptiles.DefaultAttribution)}, extra...)
	s := NewService(nil, nil, 2, opts...)
	if s.osmPreviews == nil {
		t.Fatal("OSM previews not configured")
	}
	return s
}

func TestGeoMapTileOSMComposesSizedJPEG(t *testing.T) {
	srv, calls := osmTestUpstream(t, nil)
	s := newOSMPreviewService(t, srv.URL)

	cases := []struct{ w, h, zoom, scale, wantW, wantH int }{
		{320, 160, 15, 1, 320, 160},
		{320, 160, 15, 2, 640, 320},
		{320, 160, 15, 3, 640, 320}, // scale 3 is served @2x, like Mapbox
		{256, 128, 20, 2, 512, 256}, // beyond OSM's zoom 19: upscaled
	}
	for _, tc := range cases {
		data, mime := s.GeoMapTile(50.4501, 30.5234, tc.w, tc.h, tc.zoom, tc.scale)
		if mime != "image/jpeg" {
			t.Fatalf("%+v: mime %q", tc, mime)
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%+v: decode: %v", tc, err)
		}
		if b := img.Bounds(); b.Dx() != tc.wantW || b.Dy() != tc.wantH {
			t.Fatalf("%+v: size %dx%d", tc, b.Dx(), b.Dy())
		}
	}
	if calls.Load() == 0 {
		t.Fatal("upstream never called")
	}
}

func TestGeoMapTileOSMIsByteStable(t *testing.T) {
	srv, calls := osmTestUpstream(t, nil)
	s := newOSMPreviewService(t, srv.URL)
	first, _ := s.GeoMapTile(48.8584, 2.2945, 300, 150, 16, 2)
	fetched := calls.Load()
	for i := 0; i < 3; i++ {
		again, _ := s.GeoMapTile(48.8584, 2.2945, 300, 150, 16, 2)
		if !bytes.Equal(first, again) {
			t.Fatal("repeated calls (download chunks) must return identical bytes")
		}
	}
	if calls.Load() != fetched {
		t.Fatal("cached preview must not fetch tiles again")
	}
	placeholder, _ := NewService(nil, nil, 2).GeoMapTile(48.8584, 2.2945, 300, 150, 16, 2)
	if bytes.Equal(first, placeholder) {
		t.Fatal("got the placeholder instead of the OSM preview")
	}

	// A second service with its own cache composes the same bytes from the same tiles.
	other := newOSMPreviewService(t, srv.URL)
	if again, _ := other.GeoMapTile(48.8584, 2.2945, 300, 150, 16, 2); !bytes.Equal(first, again) {
		t.Fatal("composition is not deterministic")
	}
}

func TestGeoMapTileOSMFallsBackToPlaceholder(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	srv, _ := osmTestUpstream(t, &fail)
	s := newOSMPreviewService(t, srv.URL)
	data, mime := s.GeoMapTile(40.7128, -74.0060, 256, 128, 15, 2)
	expected, expectedMime := NewService(nil, nil, 2).GeoMapTile(40.7128, -74.0060, 256, 128, 15, 2)
	if mime != expectedMime || !bytes.Equal(data, expected) {
		t.Fatal("tile failure must fall back to the deterministic placeholder")
	}
	// Negative cache: the next chunk stays on the placeholder even once tiles work.
	fail.Store(false)
	again, _ := s.GeoMapTile(40.7128, -74.0060, 256, 128, 15, 2)
	if !bytes.Equal(again, expected) {
		t.Fatal("placeholder must stay byte-identical during failure backoff")
	}
}

func TestGeoMapTileMapboxBeforeOSM(t *testing.T) {
	osmSrv, osmCalls := osmTestUpstream(t, nil)
	mapbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fakePNG)
	}))
	t.Cleanup(mapbox.Close)
	s := newOSMPreviewService(t, osmSrv.URL, WithMapboxMapTiles("test-token", t.TempDir()))
	s.mapTiles.baseURL = mapbox.URL
	data, mime := s.GeoMapTile(1, 2, 256, 128, 15, 1)
	if mime != "image/png" || !bytes.Equal(data, fakePNG) {
		t.Fatal("Mapbox must win when a token is set")
	}
	if osmCalls.Load() != 0 {
		t.Fatal("OSM tiles fetched although Mapbox answered")
	}
}

func TestWithOSMMapPreviewsNilSourceKeepsPlaceholder(t *testing.T) {
	var nilSource *maptiles.Source
	if s := NewService(nil, nil, 2, WithOSMMapPreviews(nilSource, t.TempDir(), "")); s.osmPreviews != nil {
		t.Fatal("typed-nil source must not enable OSM previews")
	}
	if s := NewService(nil, nil, 2, WithOSMMapPreviews(nil, t.TempDir(), "")); s.osmPreviews != nil {
		t.Fatal("nil source must not enable OSM previews")
	}
}

// The clients draw their own marker over location previews, so the OSM
// preview must not carry one (it would show twice).
func TestGeoMapTileOSMDrawsNoPin(t *testing.T) {
	srv, _ := osmTestUpstream(t, nil)
	s := newOSMPreviewService(t, srv.URL)
	data, _ := s.GeoMapTile(50.4501, 30.5234, 320, 160, 15, 2)
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	cx, cy := b.Dx()/2, b.Dy()/2
	// Where drawCenterPin puts the pin head (scale 2): centre minus 14*2 px.
	for _, p := range []image.Point{{cx, cy - 28}, {cx - 6, cy - 28}, {cx + 6, cy - 28}} {
		r, g, bl, _ := img.At(p.X, p.Y).RGBA()
		if r>>8 > 0xC0 && g>>8 < 0x60 && bl>>8 < 0x60 {
			t.Fatalf("pin-red pixel at %v: %d,%d,%d", p, r>>8, g>>8, bl>>8)
		}
	}
}
