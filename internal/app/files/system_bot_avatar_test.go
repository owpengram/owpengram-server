package files

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

func TestActivateSeedBotAvatarKeepsOperatorUploadButReplacesLegacySeed(t *testing.T) {
	ctx := context.Background()
	const bot = domain.GifBotUserID
	const seedID, legacyID, uploadID = int64(900001), int64(900002), int64(900003)
	t.Cleanup(func() { domain.SetSystemBotPhoto(bot, domain.Photo{ID: domain.GifBotUserPhotoID}) })

	run := func(current int64) int64 {
		t.Helper()
		media := newFakeMediaStore()
		s := &Service{media: media, log: zap.NewNop(), blobCache: newBlobMetaCache(8)}
		for _, id := range []int64{seedID, legacyID, uploadID} {
			if err := media.PutPhoto(ctx, domain.Photo{ID: id, DCID: 2}); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := s.SetCurrentProfilePhoto(ctx, domain.PeerTypeUser, bot, current, 1); err != nil {
			t.Fatal(err)
		}
		photo, ok, err := s.activateSeedBotAvatar(ctx, bot, seedID, legacyID)
		if err != nil || !ok || photo.ID != seedID {
			t.Fatalf("activate = %+v, %v, %v; want the seed photo back", photo, ok, err)
		}
		got, found, err := s.CurrentProfilePhoto(ctx, domain.PeerTypeUser, bot)
		if err != nil || !found {
			t.Fatalf("current photo: %v, %v", found, err)
		}
		return got.ID
	}
	if got := run(uploadID); got != uploadID {
		t.Fatalf("operator upload replaced: current = %d", got)
	}
	if got := run(legacyID); got != seedID {
		t.Fatalf("legacy bundled avatar kept: current = %d, want the seed", got)
	}
}
