package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func paidMediaTestPhoto(id int64) MessageMedia {
	return MessageMedia{Kind: MessageMediaKindPhoto, Photo: &Photo{ID: id, AccessHash: 1}}
}

func paidMediaTestDocument(id int64, attrs ...DocumentAttribute) MessageMedia {
	return MessageMedia{Kind: MessageMediaKindDocument, Document: &Document{ID: id, AccessHash: 1, MimeType: "video/mp4", Attributes: attrs}}
}

func TestPaidMediaItemAllowed(t *testing.T) {
	video := DocumentAttribute{Kind: DocAttrVideo, W: 10, H: 10, Duration: 3}
	cases := []struct {
		name string
		item MessageMedia
		want bool
	}{
		{"photo", paidMediaTestPhoto(1), true},
		{"video", paidMediaTestDocument(2, video), true},
		{"self-destructing photo", MessageMedia{Kind: MessageMediaKindPhoto, Photo: &Photo{ID: 1}, TTLSeconds: 10}, false},
		{"round video", paidMediaTestDocument(3, DocumentAttribute{Kind: DocAttrVideo, RoundMessage: true}), false},
		{"gif", paidMediaTestDocument(4, video, DocumentAttribute{Kind: DocAttrAnimated}), false},
		{"file", paidMediaTestDocument(5, DocumentAttribute{Kind: DocAttrFilename, FileName: "a.zip"}), false},
		{"geo", MessageMedia{Kind: MessageMediaKindGeo, Geo: &MessageGeoPoint{}}, false},
		{"nested paid media", MessageMedia{Kind: MessageMediaKindPaidMedia, PaidMedia: &MessagePaidMedia{}}, false},
	}
	for _, tc := range cases {
		item := tc.item
		if got := PaidMediaItemAllowed(&item); got != tc.want {
			t.Fatalf("%s: got %v", tc.name, got)
		}
	}
}

func TestMessagePaidMediaValid(t *testing.T) {
	valid := func() *MessagePaidMedia {
		return &MessagePaidMedia{ID: 9, Stars: 30, Items: []MessageMedia{paidMediaTestPhoto(1)}, PayeeType: PeerTypeChannel, PayeeID: 5}
	}
	if !valid().Valid() {
		t.Fatalf("valid paid media rejected")
	}
	broken := []func(*MessagePaidMedia){
		func(p *MessagePaidMedia) { p.ID = 0 },
		func(p *MessagePaidMedia) { p.Stars = 0 },
		func(p *MessagePaidMedia) { p.Stars = PaidMediaMaxStars + 1 },
		func(p *MessagePaidMedia) { p.Items = nil },
		func(p *MessagePaidMedia) {
			for len(p.Items) <= PaidMediaMaxItems {
				p.Items = append(p.Items, paidMediaTestPhoto(2))
			}
		},
		func(p *MessagePaidMedia) { p.Payload = strings.Repeat("x", PaidMediaMaxPayload+1) },
		func(p *MessagePaidMedia) { p.PayeeType = PeerType("chat") },
		func(p *MessagePaidMedia) { p.PayeeID = 0 },
	}
	for i, breakIt := range broken {
		p := valid()
		breakIt(p)
		if p.Valid() {
			t.Fatalf("case %d accepted: %+v", i, p)
		}
	}
	if !(&MessagePaidMedia{ID: 1, Stars: PaidMediaMaxStars, Items: []MessageMedia{paidMediaTestPhoto(1)}, PayeeType: PeerTypeUser, PayeeID: 1}).Valid() {
		t.Fatalf("the highest price rejected")
	}
}

func TestWithPaidMediaUnlockedCopies(t *testing.T) {
	media := &MessageMedia{Kind: MessageMediaKindPaidMedia, PaidMedia: &MessagePaidMedia{ID: 9, Stars: 30,
		Items: []MessageMedia{paidMediaTestPhoto(1)}, PayeeType: PeerTypeUser, PayeeID: 5}}
	unlocked := WithPaidMediaUnlocked(media)
	if unlocked == media || !unlocked.PaidMedia.Unlocked || media.PaidMedia.Unlocked {
		t.Fatalf("the shared snapshot was changed")
	}
	// Unlocked is never stored: a snapshot read back is locked again.
	raw, err := json.Marshal(unlocked)
	if err != nil {
		t.Fatal(err)
	}
	var back MessageMedia
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.PaidMedia == nil || back.PaidMedia.Unlocked || back.PaidMedia.ID != 9 || len(back.PaidMedia.Items) != 1 {
		t.Fatalf("round trip = %+v", back.PaidMedia)
	}
	if WithPaidMediaUnlocked(&MessageMedia{Kind: MessageMediaKindPhoto}) == nil {
		t.Fatalf("plain media lost")
	}
}

func TestPurchasedPaidMediaEventValidate(t *testing.T) {
	event := &BotAPIEvent{Key: "paid-media:pm-1", ActorUserID: 5, Date: 1, PaidMediaPurchased: &BotAPIPaidMediaPurchased{Payload: "p"}}
	if !BotAPIUpdatePurchasedPaidMedia.IsEventKind() || !event.Validate(BotAPIUpdatePurchasedPaidMedia) {
		t.Fatalf("valid event refused")
	}
	if event.Validate(BotAPIUpdatePoll) {
		t.Fatalf("event accepted for another kind")
	}
	event.ActorUserID = 0
	if event.Validate(BotAPIUpdatePurchasedPaidMedia) {
		t.Fatalf("event without a buyer accepted")
	}
	if BotAPIUpdateKindOptIn(BotAPIUpdatePurchasedPaidMedia) {
		t.Fatalf("purchased_paid_media is in the default update set")
	}
}
