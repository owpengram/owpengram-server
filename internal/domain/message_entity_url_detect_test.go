package domain

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16Slice(t *testing.T, text string, offset, length int) string {
	t.Helper()
	units := utf16.Encode([]rune(text))
	if offset < 0 || length <= 0 || offset+length > len(units) {
		t.Fatalf("entity [%d,+%d) out of range of %d UTF-16 units", offset, length, len(units))
	}
	return string(utf16.Decode(units[offset : offset+length]))
}

// The broadcast case: emoji (one BMP + variation selector, one astral) before
// a bare domain and an https URL, plus a mention after them.
func TestDetectAutomaticMessageEntitiesWithURLsEmojiOffsets(t *testing.T) {
	msg := "⚠️ Update before 31 Dec: owpengram.org 👉 https://github.com/owpengram/releases @owpengram"
	got := DetectAutomaticMessageEntitiesWithURLs(msg, nil, nil)
	want := []MessageEntity{
		{Type: MessageEntityURL, Offset: 25, Length: 13},
		{Type: MessageEntityURL, Offset: 42, Length: 37},
		{Type: MessageEntityMention, Offset: 80, Length: 10},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entities = %+v\nwant       %+v", got, want)
	}
	texts := []string{"owpengram.org", "https://github.com/owpengram/releases", "@owpengram"}
	for i, e := range got {
		if s := utf16Slice(t, msg, e.Offset, e.Length); s != texts[i] {
			t.Fatalf("entity %d covers %q, want %q", i, s, texts[i])
		}
	}
}

func TestDetectAutomaticMessageEntitiesWithURLsRules(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want []MessageEntity
	}{
		{
			name: "trailing punctuation is not part of the link",
			msg:  "Get it at https://owpengram.org/download.",
			want: []MessageEntity{{Type: MessageEntityURL, Offset: 10, Length: 30}},
		},
		{
			name: "mention inside a URL path is not a mention",
			msg:  "see https://t.me/@scam now",
			want: []MessageEntity{{Type: MessageEntityURL, Offset: 4, Length: 18}},
		},
		{
			name: "email and fake TLD are not links",
			msg:  "write a@b.com or open file.notatld",
			want: nil,
		},
		{
			name: "plain text stays empty",
			msg:  "Hello there",
			want: nil,
		},
		{
			name: "unknown custom scheme is not promoted without an acceptor",
			msg:  "open owpg://resolve?domain=x",
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectAutomaticMessageEntitiesWithURLs(tc.msg, nil, nil)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("entities = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDetectAutomaticMessageEntitiesWithURLsCustomSchemeAndOccupied(t *testing.T) {
	msg := "open owpg://resolve?domain=x or owpengram.org"
	accept := func(raw string) bool { return strings.HasPrefix(raw, "owpg://") }
	got := DetectAutomaticMessageEntitiesWithURLs(msg, nil, accept)
	want := []MessageEntity{
		{Type: MessageEntityURL, Offset: 5, Length: 23},
		{Type: MessageEntityURL, Offset: 32, Length: 13},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entities = %+v, want %+v", got, want)
	}
	// An occupied range (for example a client's own entity) wins.
	got = DetectAutomaticMessageEntitiesWithURLs(msg, []MessageEntitySpan{{Offset: 30, Length: 6}}, accept)
	want = want[:1]
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("with occupied: entities = %+v, want %+v", got, want)
	}
}
