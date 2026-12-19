package domain

import (
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"strings"
	"testing"
)

// wave4-content: widget payload packing and limits.

func TestPackWidgetHTMLIsZlibClientsInflate(t *testing.T) {
	html := "<div>" + strings.Repeat("hello widget ", 500) + "</div>"
	packed, err := PackWidgetHTML(html)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if len(packed) > WidgetMaxPackedBytes || !WidgetPayloadPacked(packed) {
		t.Fatalf("packed %d bytes, packed=%v", len(packed), WidgetPayloadPacked(packed))
	}
	reader, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatalf("zlib header: %v", err)
	}
	raw, err := io.ReadAll(reader)
	if err != nil || string(raw) != html {
		t.Fatalf("inflate = %d bytes, %v", len(raw), err)
	}
	if WidgetHTML(packed) != html {
		t.Fatal("WidgetHTML did not inflate the payload")
	}
	// A legacy raw payload is packed for clients and read back as is.
	legacy := []byte("<b>old</b>")
	if WidgetPayloadPacked(legacy) || WidgetHTML(legacy) != "<b>old</b>" || WidgetHTML(WidgetClientPayload(legacy)) != "<b>old</b>" {
		t.Fatal("legacy raw payload handling")
	}
}

func TestPackWidgetHTMLLimits(t *testing.T) {
	for name, test := range map[string]struct {
		html string
		want error
	}{
		"empty":       {"", ErrWidgetHTMLInvalid},
		"NUL":         {"a\x00b", ErrWidgetHTMLInvalid},
		"not UTF-8":   {"a\xffb", ErrWidgetHTMLInvalid},
		"over 32 KB":  {strings.Repeat("a", WidgetMaxHTMLBytes+1), ErrWidgetTooLarge},
		"exact 32 KB": {strings.Repeat("a", WidgetMaxHTMLBytes), nil},
	} {
		if _, err := PackWidgetHTML(test.html); !errors.Is(err, test.want) {
			t.Fatalf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}

func TestWidgetClamps(t *testing.T) {
	if w, h := ClampWidgetSize(10, 10); w != WidgetMinWidth || h != WidgetMinHeight {
		t.Fatalf("small = %d x %d", w, h)
	}
	if w, h := ClampWidgetSize(0, 0); w != 0 || h != 0 {
		t.Fatalf("unset = %d x %d, want client default", w, h)
	}
	if _, h := ClampWidgetSize(300, 9000); h != WidgetMaxHeight {
		t.Fatalf("tall = %d", h)
	}
	for in, want := range map[int]int{0: WidgetDefaultCacheSec, 1: WidgetMinCacheSec, 60: 60, 99999: WidgetMaxCacheSec} {
		if got := ClampWidgetCacheTime(in); got != want {
			t.Fatalf("cache %d = %d, want %d", in, got, want)
		}
	}
	if !ValidWidgetData("") || ValidWidgetData("a\x00") || ValidWidgetData(strings.Repeat("a", WidgetMaxDataBytes+1)) {
		t.Fatal("ValidWidgetData")
	}
	if id, ok := ParseWidgetIDString(WidgetIDString(1234567890123)); !ok || id != 1234567890123 {
		t.Fatalf("widget id round trip = %d %v", id, ok)
	}
	if _, ok := ParseWidgetIDString("0"); ok {
		t.Fatal("zero widget id accepted")
	}
}
