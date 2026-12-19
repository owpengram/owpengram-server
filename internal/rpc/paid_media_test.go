package rpc

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/domain"
)

// wave3-paidmedia unit tests: the projection fails closed and the viewer
// check never changes shared snapshots.

func testPaidMediaSnapshot(payee domain.Peer) *domain.MessageMedia {
	return &domain.MessageMedia{Kind: domain.MessageMediaKindPaidMedia, PaidMedia: &domain.MessagePaidMedia{
		ID: 4242, Stars: 30, PayeeType: payee.Type, PayeeID: payee.ID, Payload: "order-77",
		Items: []domain.MessageMedia{
			{Kind: domain.MessageMediaKindPhoto, Photo: &domain.Photo{ID: 0x1111222233334444, AccessHash: 0x5555666677778888, DCID: 1,
				FileReference: []byte("photo-ref"),
				Sizes: []domain.PhotoSize{
					{Kind: domain.PhotoSizeKindStripped, Type: "i", Bytes: []byte{1, 40, 40}},
					{Kind: domain.PhotoSizeKindDefault, Type: "x", W: 800, H: 600, Size: 1000},
				}}},
			{Kind: domain.MessageMediaKindDocument, Video: true, Document: &domain.Document{ID: 0x0123456789ABCDEF, AccessHash: 0x7EDCBA9876543210,
				DCID: 1, MimeType: "video/mp4", FileReference: []byte("video-ref"),
				Attributes: []domain.DocumentAttribute{{Kind: domain.DocAttrVideo, W: 640, H: 360, Duration: 12}}}},
		},
	}}
}

func encodePaidMediaTL(t *testing.T, value bin.Encoder) []byte {
	t.Helper()
	var buf bin.Buffer
	if err := value.Encode(&buf); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return buf.Raw()
}

func TestTGPaidMediaFailsClosed(t *testing.T) {
	media := testPaidMediaSnapshot(domain.Peer{Type: domain.PeerTypeChannel, ID: 9})
	locked, ok := tgMessageMedia(media).(*tg.MessageMediaPaidMedia)
	if !ok || locked.StarsAmount != 30 || len(locked.ExtendedMedia) != 2 {
		t.Fatalf("locked = %#v", tgMessageMedia(media))
	}
	photo, ok := locked.ExtendedMedia[0].(*tg.MessageExtendedMediaPreview)
	if !ok || photo.W != 800 || photo.H != 600 {
		t.Fatalf("photo preview = %#v", locked.ExtendedMedia[0])
	}
	if thumb, ok := photo.GetThumb(); !ok || thumb.(*tg.PhotoStrippedSize).Type != "i" {
		t.Fatalf("photo preview thumb = %#v", photo.Thumb)
	}
	video, ok := locked.ExtendedMedia[1].(*tg.MessageExtendedMediaPreview)
	if !ok || video.VideoDuration != 12 || video.W != 640 {
		t.Fatalf("video preview = %#v", locked.ExtendedMedia[1])
	}
	// Nothing that names a file is on the wire.
	raw := encodePaidMediaTL(t, locked)
	for _, secret := range [][]byte{[]byte("photo-ref"), []byte("video-ref"), []byte("order-77"), {0x44, 0x44, 0x33, 0x33, 0x22, 0x22, 0x11, 0x11}} {
		if bytes.Contains(raw, secret) {
			t.Fatalf("locked paid media leaks %x", secret)
		}
	}

	unlocked, ok := tgMessageMedia(domain.WithPaidMediaUnlocked(media)).(*tg.MessageMediaPaidMedia)
	if !ok || len(unlocked.ExtendedMedia) != 2 {
		t.Fatalf("unlocked = %#v", unlocked)
	}
	full, ok := unlocked.ExtendedMedia[0].(*tg.MessageExtendedMedia)
	if !ok {
		t.Fatalf("unlocked photo = %#v", unlocked.ExtendedMedia[0])
	}
	if p, ok := full.Media.(*tg.MessageMediaPhoto); !ok || p.Photo.(*tg.Photo).ID != 0x1111222233334444 {
		t.Fatalf("unlocked photo media = %#v", full.Media)
	}
	if bytes.Contains(encodePaidMediaTL(t, unlocked), []byte("order-77")) {
		t.Fatalf("the bot payload reached a client")
	}
	if media.PaidMedia.Unlocked {
		t.Fatalf("unlocking changed the snapshot")
	}
}

func TestUnlockPaidMediaForTheSellingBotOnly(t *testing.T) {
	r := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	ctx := context.Background()
	const botID, buyerID = int64(700), int64(800)
	media := testPaidMediaSnapshot(domain.Peer{Type: domain.PeerTypeUser, ID: botID})
	msgs := []domain.Message{{ID: 1, Media: media}, {ID: 2, Body: "plain"}}

	out := r.unlockPaidMediaMessages(ctx, botID, msgs)
	if !domain.PaidMediaOf(out[0].Media).Unlocked {
		t.Fatalf("the selling bot does not see its media")
	}
	if domain.PaidMediaOf(msgs[0].Media).Unlocked {
		t.Fatalf("the shared slice was changed")
	}
	// No purchase store: a buyer stays locked (fail closed).
	if got := r.unlockPaidMediaMessages(ctx, buyerID, msgs); domain.PaidMediaOf(got[0].Media).Unlocked {
		t.Fatalf("a non-buyer sees the media")
	}
	diff := r.unlockPaidMediaDifference(ctx, buyerID, domain.UpdateDifference{Events: []domain.UpdateEvent{{Message: msgs[0]}}})
	if domain.PaidMediaOf(diff.Events[0].Message.Media).Unlocked {
		t.Fatalf("difference unlocked for a non-buyer")
	}
	if updates := r.paidMediaExtendedMediaUpdates(ctx, buyerID, domain.Peer{Type: domain.PeerTypeUser, ID: botID}, []int{1}); len(updates.Updates) != 0 {
		t.Fatalf("getExtendedMedia without messages = %#v", updates.Updates)
	}
}

func TestBuildPaidMediaValidation(t *testing.T) {
	r := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	ctx := context.Background()
	channel := domain.Peer{Type: domain.PeerTypeChannel, ID: 9}
	for _, stars := range []int64{0, -1, domain.PaidMediaMaxStars + 1} {
		_, err := r.buildPaidMedia(ctx, 5, channel, &tg.InputMediaPaidMedia{StarsAmount: stars,
			ExtendedMedia: []tg.InputMediaClass{&tg.InputMediaPhoto{ID: &tg.InputPhoto{ID: 1}}}})
		if err == nil || !strings.Contains(err.Error(), "STARS_AMOUNT_INVALID") {
			t.Fatalf("stars %d: %v", stars, err)
		}
	}
	// A regular user can't sell media in a private chat.
	_, err := r.buildPaidMedia(ctx, 5, domain.Peer{Type: domain.PeerTypeUser, ID: 6}, &tg.InputMediaPaidMedia{StarsAmount: 10,
		ExtendedMedia: []tg.InputMediaClass{&tg.InputMediaPhoto{ID: &tg.InputPhoto{ID: 1}}}})
	if err == nil || !strings.Contains(err.Error(), "MEDIA_INVALID") {
		t.Fatalf("private paid media from a user: %v", err)
	}
	if _, err := r.resolvePaidMediaItems(ctx, 5, nil); err == nil {
		t.Fatalf("empty paid media accepted")
	}
	if _, err := r.resolvePaidMediaItems(ctx, 5, []tg.InputMediaClass{&tg.InputMediaGeoPoint{GeoPoint: &tg.InputGeoPoint{}}}); err == nil {
		t.Fatalf("a location accepted as paid media")
	}
	// inputMediaPaidMedia anywhere but messages.sendMedia is refused.
	if _, err := r.resolveInputMedia(ctx, 5, &tg.InputMediaPaidMedia{StarsAmount: 10}); err == nil {
		t.Fatalf("paid media resolved outside sendMedia")
	}
}

func TestUnlockPaidMediaEchoOnlyTouchesPaidMedia(t *testing.T) {
	media := testPaidMediaSnapshot(domain.Peer{Type: domain.PeerTypeChannel, ID: 9})
	echo := &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateMessageID{ID: 1, RandomID: 2},
		&tg.UpdateNewChannelMessage{Message: &tg.Message{ID: 1, Media: tgMessageMedia(media)}},
	}}
	unlockPaidMediaEcho(echo, media)
	got := echo.Updates[1].(*tg.UpdateNewChannelMessage).Message.(*tg.Message).Media.(*tg.MessageMediaPaidMedia)
	if _, ok := got.ExtendedMedia[0].(*tg.MessageExtendedMedia); !ok {
		t.Fatalf("echo still locked: %#v", got.ExtendedMedia[0])
	}
	if media.PaidMedia.Unlocked {
		t.Fatalf("echo unlock changed the snapshot")
	}
}
