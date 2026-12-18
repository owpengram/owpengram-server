package files

import (
	"context"
	"slices"
	"time"

	"telesrv/internal/domain"
)

// activateSeedBotAvatar makes the bundled avatar a built-in bot's current photo,
// unless an operator uploaded another one through the admin console: that choice
// must survive restarts, so it is kept and published to the in-process identity
// instead. It returns the seed photo either way (callers record its DC/thumbnail
// as the compiled fallback). legacyPhotoIDs are earlier bundled avatars: one of
// them as the current photo is replaced by the seed, not kept as an upload.
func (s *Service) activateSeedBotAvatar(ctx context.Context, botUserID, seedPhotoID int64, legacyPhotoIDs ...int64) (domain.Photo, bool, error) {
	current, found, err := s.CurrentProfilePhoto(ctx, domain.PeerTypeUser, botUserID)
	if err != nil {
		return domain.Photo{}, false, err
	}
	if found && current.ID != seedPhotoID && !slices.Contains(legacyPhotoIDs, current.ID) {
		domain.SetSystemBotPhoto(botUserID, current)
		return s.media.GetPhoto(ctx, seedPhotoID)
	}
	return s.SetCurrentProfilePhoto(ctx, domain.PeerTypeUser, botUserID, seedPhotoID, int(time.Now().Unix()))
}
