package speechmodels

import (
	"reflect"
	"regexp"
	"testing"
)

var (
	sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func TestManifestIsWellFormed(t *testing.T) {
	if len(Records) != 43 {
		t.Fatalf("records = %d, want 43", len(Records))
	}
	ids := map[int64]string{}
	hashes := map[int64]string{}
	digests := map[string]string{}
	lineVersions := map[string]map[int]bool{}
	var total int64
	for _, r := range Records {
		name := r.FileName + "@" + r.Commit[:7]
		if r.DocumentID <= 0 || r.AccessHash == 0 {
			t.Errorf("%s: document id/hash %d/%d", name, r.DocumentID, r.AccessHash)
		}
		if other, dup := ids[r.DocumentID]; dup {
			t.Errorf("%s: document id shared with %s", name, other)
		}
		ids[r.DocumentID] = name
		if other, dup := hashes[r.AccessHash]; dup {
			t.Errorf("%s: access hash shared with %s", name, other)
		}
		hashes[r.AccessHash] = name
		if !sha256RE.MatchString(r.SHA256) {
			t.Errorf("%s: sha256 %q", name, r.SHA256)
		}
		if other, dup := digests[r.SHA256]; dup {
			t.Errorf("%s: same file as %s", name, other)
		}
		digests[r.SHA256] = name
		if !commitRE.MatchString(r.Commit) {
			t.Errorf("%s: commit %q is not a full sha", name, r.Commit)
		}
		if r.Path != "models/"+r.FileName {
			t.Errorf("%s: path %q", name, r.Path)
		}
		if r.Size <= 0 || r.Size > 95<<20 {
			t.Errorf("%s: size %d", name, r.Size)
		}
		if r.MinVersion < 1 || r.MinVersion > 9 {
			t.Errorf("%s: min version %d", name, r.MinVersion)
		}
		if len(r.Languages) == 0 {
			t.Errorf("%s: no languages", name)
		}
		seen := map[string]bool{}
		for _, l := range r.Languages {
			if l == "" || seen[l] {
				t.Errorf("%s: language %q empty or repeated", name, l)
			}
			seen[l] = true
		}
		if lineVersions[r.FileName] == nil {
			lineVersions[r.FileName] = map[int]bool{}
		}
		if lineVersions[r.FileName][r.MinVersion] {
			t.Errorf("%s: two records of one line at version %d", name, r.MinVersion)
		}
		lineVersions[r.FileName][r.MinVersion] = true
		total += r.Size
	}
	if total != 1394263125 {
		t.Errorf("total size = %d, want 1394263125", total)
	}
}

func fileNames(records []Record) []string {
	out := make([]string, len(records))
	for i, r := range records {
		out[i] = r.FileName + "@" + r.Commit[:7]
	}
	return out
}

func TestForVersionPicksTheNewestReadableRecordPerLine(t *testing.T) {
	v3 := []string{
		"tinylid.bin.gz@25cfa0b", "silero_vad.onnx.gz@3a60772",
		"en-ru-uk.tzf.gz@5807974", "en-es-it-pt.tzf.gz@5807974", "uz.tzf.gz@5807974", "en-fa.tzf.gz@5807974", "en-km.tzf.gz@5807974",
	}
	v6 := []string{
		"tinylid.bin.gz@25cfa0b", "silero_vad.onnx.gz@3a60772",
		"en-ru-uk.tzf.gz@5807974", "en-es-it-pt.tzf.gz@5807974", "uz.tzf.gz@5807974", "en-fa.tzf.gz@5807974", "en-km.tzf.gz@5807974",
		"ar.tzf.gz@42d8e11", "id-ms.tzf.gz@9340f7f", "fr-de.tzf.gz@9340f7f", "zh.tzf.gz@2b451db",
		"tr-az.tzf.gz@010dff5", "hi-mr-ur.tzf.gz@bcf0eb1", "pl-cs-sk.tzf.gz@074a327",
	}
	v7 := append([]string(nil), v6...)
	v7[1] = "silero_vad.onnx.gz@890dcd1"
	v7[7] = "ar.tzf.gz@890dcd1"
	v8 := append([]string{v7[0], v7[1], "tinypar.tpar.gz@7c066a2"}, v7[2:]...)

	cases := []struct {
		version int
		want    []string
	}{
		{version: 2, want: []string{}},
		{version: 3, want: v3},
		{version: 6, want: v6},
		{version: 7, want: v7},
		{version: 8, want: v8},
	}
	for _, tc := range cases {
		got := fileNames(ForVersion(tc.version, nil))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("version %d:\n got %v\nwant %v", tc.version, got, tc.want)
		}
	}

	v9 := ForVersion(9, nil)
	if len(v9) != 41 {
		t.Fatalf("version 9 records = %d, want 41", len(v9))
	}
	for _, r := range v9 {
		if r.FileName == "ar.tzf.gz" && r.MinVersion != 7 || r.FileName == "silero_vad.onnx.gz" && r.MinVersion != 7 {
			t.Errorf("version 9 serves %s at min version %d", r.FileName, r.MinVersion)
		}
	}
	// English belongs to the first pack listing it; fa and bn to their own
	// packs before en-fa and gu-bn-pa-si-or-as.
	index := map[string]int{}
	for i, r := range v9 {
		index[r.FileName] = i
	}
	if v9[3].FileName != "en-ru-uk.tzf.gz" {
		t.Errorf("first pack = %s, want en-ru-uk.tzf.gz", v9[3].FileName)
	}
	if index["fa.tzf.gz"] > index["en-fa.tzf.gz"] || index["bn.tzf.gz"] > index["gu-bn-pa-si-or-as.tzf.gz"] {
		t.Errorf("dedicated packs must come first: %v", fileNames(v9))
	}
	if got := ForVersion(1000, nil); len(got) != 41 {
		t.Errorf("version 1000 records = %d, want 41", len(got))
	}
}

func TestForVersionServesOnlyAvailableRecords(t *testing.T) {
	// The newer Arabic and VAD not stored yet: the older ones serve.
	got := ForVersion(9, func(r Record) bool {
		return r.Commit != "890dcd172bbcb04db72b5539b44c519a920670a4"
	})
	for _, r := range got {
		if (r.FileName == "ar.tzf.gz" || r.FileName == "silero_vad.onnx.gz") && r.MinVersion == 7 {
			t.Errorf("served %s v%d, which is not stored", r.FileName, r.MinVersion)
		}
	}
	if len(got) != 41 {
		t.Errorf("records = %d, want 41 (older files stand in)", len(got))
	}
	// Only tinylid and the VAD stored: nothing to offer.
	got = ForVersion(9, func(r Record) bool { return !r.IsPack() })
	if got == nil || len(got) != 0 {
		t.Errorf("without packs = %v, want an empty non-nil list", fileNames(got))
	}
}

func TestRecordURL(t *testing.T) {
	r := Records[0]
	want := "https://raw.githubusercontent.com/dkaraush/tinyasr/25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6/models/tinylid.bin.gz"
	if got := r.URL(""); got != want {
		t.Errorf("URL = %s", got)
	}
	if got := r.URL("https://mirror.example/tinyasr/"); got != "https://mirror.example/tinyasr/25cfa0b2a486b4f72b5fd59fdd8c86367a8870b6/models/tinylid.bin.gz" {
		t.Errorf("mirror URL = %s", got)
	}
}
