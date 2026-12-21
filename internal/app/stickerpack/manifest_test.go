package stickerpack

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
)

// mutate decodes pack.json of the animals pack, lets fn change it and
// returns the encoded result.
func mutate(t *testing.T, fn func(m map[string]any)) []byte {
	t.Helper()
	files := animalsPack(1, "Animals").build(t)
	var m map[string]any
	if err := json.Unmarshal(files[ManifestFile], &m); err != nil {
		t.Fatal(err)
	}
	fn(m)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func firstSet(m map[string]any) map[string]any { return m["sets"].([]any)[0].(map[string]any) }
func firstItem(m map[string]any) map[string]any {
	return firstSet(m)["items"].([]any)[0].(map[string]any)
}

func TestParseManifestRejects(t *testing.T) {
	cases := map[string]struct {
		fn   func(m map[string]any)
		want string
	}{
		"format":         {func(m map[string]any) { m["format"] = 2 }, "format"},
		"unknown field":  {func(m map[string]any) { m["surprise"] = true }, "surprise"},
		"no license":     {func(m map[string]any) { delete(m, "license") }, "license"},
		"bad pack id":    {func(m map[string]any) { m["pack_id"] = "Bad Id" }, "pack_id"},
		"version zero":   {func(m map[string]any) { m["version"] = 0 }, "version"},
		"path traversal": {func(m map[string]any) { firstItem(m)["file"] = "../evil.webm" }, "path"},
		"absolute path":  {func(m map[string]any) { firstItem(m)["file"] = "/etc/passwd" }, "path"},
		"bad sha":        {func(m map[string]any) { firstItem(m)["sha256"] = "abc" }, "sha256"},
		"no emoji":       {func(m map[string]any) { firstItem(m)["emoji"] = []string{} }, "emoji"},
		"upper keyword":  {func(m map[string]any) { firstItem(m)["keywords"] = []string{"Cat"} }, "keyword"},
		"bad short name": {func(m map[string]any) { firstSet(m)["short_name"] = "bad name" }, "short_name"},
		"unknown type":   {func(m map[string]any) { firstSet(m)["type"] = "gifs" }, "type"},
		"system key":     {func(m map[string]any) { firstSet(m)["system_key"] = "animated_emoji" }, "system"},
		"loose documents": {func(m map[string]any) {
			m["documents"] = []any{map[string]any{"document_id": 9, "access_hash": 1, "file": "documents/9.tgs",
				"sha256": strings.Repeat("a", 64), "size": 10, "mime": MimeTGS}}
		}, "system"},
		"raw attributes": {func(m map[string]any) { firstItem(m)["attributes"] = []any{} }, "attributes"},
		"no items":       {func(m map[string]any) { firstSet(m)["items"] = []any{} }, "item"},
		"mime vs format": {func(m map[string]any) { firstItem(m)["mime"] = MimeTGS }, "mime"},
		"duplicate doc id": {func(m map[string]any) {
			items := firstSet(m)["items"].([]any)
			items[1].(map[string]any)["document_id"] = items[0].(map[string]any)["document_id"]
		}, "document"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseManifest(mutate(t, tc.fn))
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(strings.ToLower(err.Error()), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestParseManifestSetHashFromRawSetJSON(t *testing.T) {
	raw := animalsPack(1, "Animals").build(t)[ManifestFile]
	m, err := ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Sets []json.RawMessage `json:"sets"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(top.Sets[0])
	if want := int32(binary.BigEndian.Uint32(sum[:4])); int32(m.Sets[0].Hash) != want {
		t.Fatalf("hash = %d, want %d", m.Sets[0].Hash, want)
	}
	// A title change changes the hash, so clients refetch the set.
	m2, err := ParseManifest(animalsPack(2, "Other").build(t)[ManifestFile])
	if err != nil {
		t.Fatal(err)
	}
	if m2.Sets[0].Hash == m.Sets[0].Hash {
		t.Fatal("hash unchanged by a title change")
	}
}

func TestParseManifestDefaults(t *testing.T) {
	m, err := ParseManifest(mutate(t, func(m map[string]any) {
		delete(firstSet(m), "featured_order")
	}))
	if err != nil {
		t.Fatal(err)
	}
	if m.Sets[0].Order() != defaultFeaturedOrd {
		t.Fatalf("order = %d", m.Sets[0].Order())
	}
}
