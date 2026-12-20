package domain

import (
	"sort"
	"testing"
)

func sortedTargets(ts []MediaRefTarget) []MediaRefTarget {
	out := append([]MediaRefTarget(nil), ts...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Every Photo/Document reachable from a media snapshot is a reference, not
// only the top-level ones: a link preview's photo, a service action's photo,
// game and paid media all used to be missed, so the storage sweep deleted
// media still shown in chats.
func TestExtractMediaRefTargetsFindsNestedMedia(t *testing.T) {
	media := &MessageMedia{
		Kind:           MessageMediaKindPhoto,
		Photo:          &Photo{ID: 1},
		LivePhotoVideo: &Document{ID: 2},
		WebPage:        &MessageWebPage{Photo: &Photo{ID: 3}},
		ServiceAction:  &MessageServiceAction{Photo: &Photo{ID: 4}},
		Game:           &MessageGame{Photo: &Photo{ID: 5}, Document: &Document{ID: 6}},
		PaidMedia: &MessagePaidMedia{Items: []MessageMedia{
			{Photo: &Photo{ID: 7}},
			{Document: &Document{ID: 8}},
			{Photo: &Photo{ID: 1}}, // duplicate
		}},
	}
	got := sortedTargets(ExtractMediaRefTargets(media))
	want := []MediaRefTarget{
		{MediaKindDocument, 2}, {MediaKindDocument, 6}, {MediaKindDocument, 8},
		{MediaKindPhoto, 1}, {MediaKindPhoto, 3}, {MediaKindPhoto, 4}, {MediaKindPhoto, 5}, {MediaKindPhoto, 7},
	}
	if len(got) != len(want) {
		t.Fatalf("targets = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("targets = %v, want %v", got, want)
		}
	}
}

func TestExtractMediaRefTargetsIgnoresEmpty(t *testing.T) {
	if got := ExtractMediaRefTargets(nil); got != nil {
		t.Fatalf("nil media targets = %v", got)
	}
	if got := ExtractMediaRefTargets(&MessageMedia{Photo: &Photo{}}); len(got) != 0 {
		t.Fatalf("zero-id photo targets = %v", got)
	}
}
