package domain

import "testing"

func TestForYouPostQualifies(t *testing.T) {
	sticker := &MessageMedia{Kind: MessageMediaKindDocument, Document: &Document{
		MimeType: "video/webm", Attributes: []DocumentAttribute{{Kind: DocAttrVideo}, {Kind: DocAttrSticker}}}}
	video := &MessageMedia{Kind: MessageMediaKindDocument, Document: &Document{MimeType: "video/mp4"}}
	file := &MessageMedia{Kind: MessageMediaKindDocument, Document: &Document{MimeType: "application/zip"}}
	cases := []struct {
		name  string
		media *MessageMedia
		text  string
		want  bool
	}{
		{"short text", nil, "Ты кто", false},
		{"mention only", nil, "@respect owner", false},
		{"link only", nil, "https://me.owpengram.org/kanal_eftiona", false},
		{"real text", nil, "Дизайнов не будет дтек запрещает", true},
		{"photo without text", &MessageMedia{Kind: MessageMediaKindPhoto}, "", true},
		{"video without text", video, "", true},
		{"video sticker", sticker, "", false},
		{"dice", &MessageMedia{Kind: MessageMediaKindDice}, "", false},
		{"forwarded story", &MessageMedia{Kind: MessageMediaKindStory}, "look at this story of mine", false},
		{"file without text", file, "v2", false},
		{"file with text", file, "new build of the client for Windows", true},
	}
	for _, c := range cases {
		if got := ForYouPostQualifies(ForYouMediaClassOf(c.media), c.text); got != c.want {
			t.Errorf("%s: qualifies = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestForYouTitleQualifies(t *testing.T) {
	for title, want := range map[string]bool{".": false, ".....": false, "hb": false, "دن": false, "ard": true, "Nibfy": true, "Канал котика": true} {
		if got := ForYouTitleQualifies(title); got != want {
			t.Errorf("%q: qualifies = %v, want %v", title, got, want)
		}
	}
}
