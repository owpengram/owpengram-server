package rpc

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// wave4-business: a connected bot edits the business account's profile, each
// with its right. The changes go through the same account handlers the
// owner's own clients call, run as the owner, so they are validated and
// pushed to the owner's sessions the same way.

func (r *Router) businessConnectionWithRight(ctx context.Context, botID int64, connectionID string, right func(domain.BusinessBotRights) bool) (domain.BusinessBotConnection, error) {
	conn, err := r.BotAPIBusinessConnectionForAction(ctx, botID, connectionID)
	if err != nil {
		return domain.BusinessBotConnection{}, err
	}
	if err := businessRight(right(conn.Rights)); err != nil {
		return domain.BusinessBotConnection{}, err
	}
	return conn, nil
}

// BotAPISetBusinessAccountName is setBusinessAccountName (can_edit_name).
func (r *Router) BotAPISetBusinessAccountName(ctx context.Context, botID int64, connectionID, firstName, lastName string) (bool, error) {
	firstName, lastName = strings.TrimSpace(firstName), strings.TrimSpace(lastName)
	if firstName == "" || utf8.RuneCountInString(firstName) > 64 {
		return false, errors.New("FIRSTNAME_INVALID")
	}
	if utf8.RuneCountInString(lastName) > 64 {
		return false, errors.New("LASTNAME_INVALID")
	}
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.EditName })
	if err != nil {
		return false, err
	}
	req := &tg.AccountUpdateProfileRequest{}
	req.SetFirstName(firstName)
	req.SetLastName(lastName)
	if _, err := r.onAccountUpdateProfile(botAPIAdminContext(ctx, conn.OwnerUserID), req); err != nil {
		return false, err
	}
	return true, nil
}

// BotAPISetBusinessAccountBio is setBusinessAccountBio (can_edit_bio).
func (r *Router) BotAPISetBusinessAccountBio(ctx context.Context, botID int64, connectionID, bio string) (bool, error) {
	if utf8.RuneCountInString(bio) > 140 {
		return false, errors.New("ABOUT_TOO_LONG")
	}
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.EditBio })
	if err != nil {
		return false, err
	}
	req := &tg.AccountUpdateProfileRequest{}
	req.SetAbout(bio)
	if _, err := r.onAccountUpdateProfile(botAPIAdminContext(ctx, conn.OwnerUserID), req); err != nil {
		return false, err
	}
	return true, nil
}

// BotAPISetBusinessAccountUsername is setBusinessAccountUsername
// (can_edit_username); an empty username removes it.
func (r *Router) BotAPISetBusinessAccountUsername(ctx context.Context, botID int64, connectionID, username string) (bool, error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if utf8.RuneCountInString(username) > 32 {
		return false, errors.New("USERNAME_INVALID")
	}
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.EditUsername })
	if err != nil {
		return false, err
	}
	if _, err := r.onAccountUpdateUsername(botAPIAdminContext(ctx, conn.OwnerUserID), username); err != nil {
		if e, ok := tgerr.As(err); ok && e.Type == "USERNAME_NOT_MODIFIED" {
			return true, nil
		}
		return false, err
	}
	return true, nil
}

// BotAPISetBusinessAccountProfilePhoto is setBusinessAccountProfilePhoto
// (can_edit_profile_photo). isPublic sets the public (fallback) photo shown
// to users the main photo is hidden from.
func (r *Router) BotAPISetBusinessAccountProfilePhoto(ctx context.Context, botID int64, connectionID string, animated bool, data []byte, mainFrameTimestamp float64, isPublic bool) (bool, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.EditProfilePhoto })
	if err != nil {
		return false, err
	}
	if r.deps.Files == nil {
		return false, errors.New("METHOD_NOT_FOUND")
	}
	files, ok := r.deps.Files.(botAvatarFromBytes)
	if !ok {
		return false, errors.New("METHOD_NOT_FOUND")
	}
	if len(data) == 0 {
		return false, errors.New("PHOTO_INVALID")
	}
	if mainFrameTimestamp < 0 {
		mainFrameTimestamp = 0
	}
	owner := conn.OwnerUserID
	var photo domain.Photo
	if animated {
		photo, err = files.CreateAvatarVideoFromBytes(ctx, data, owner, mainFrameTimestamp)
	} else {
		photo, err = files.CreateAvatarFromBytes(ctx, data, owner)
	}
	if err != nil {
		if errors.Is(err, domain.ErrPhotoInvalid) {
			return false, errors.New("PHOTO_INVALID")
		}
		return false, err
	}
	kind := domain.ProfilePhotoKindProfile
	if isPublic {
		kind = domain.ProfilePhotoKindFallback
	}
	photo, found, err := r.deps.Files.SetCurrentProfilePhotoKind(ctx, domain.PeerTypeUser, owner, kind, photo.ID, int(r.clock.Now().Unix()))
	if err != nil {
		return false, err
	}
	if !found {
		return false, errors.New("PHOTO_INVALID")
	}
	r.photosPhotoForSelf(ctx, owner, photo, kind)
	return true, nil
}

// BotAPIRemoveBusinessAccountProfilePhoto is removeBusinessAccountProfilePhoto
// (can_edit_profile_photo): the current main or public photo is deleted.
func (r *Router) BotAPIRemoveBusinessAccountProfilePhoto(ctx context.Context, botID int64, connectionID string, isPublic bool) (bool, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.EditProfilePhoto })
	if err != nil {
		return false, err
	}
	if r.deps.Files == nil {
		return false, errors.New("METHOD_NOT_FOUND")
	}
	owner := conn.OwnerUserID
	kind := domain.ProfilePhotoKindProfile
	if isPublic {
		kind = domain.ProfilePhotoKindFallback
	}
	current, found, err := r.deps.Files.CurrentProfilePhotoKind(ctx, domain.PeerTypeUser, owner, kind)
	if err != nil {
		return false, err
	}
	if found && current.ID != 0 {
		if _, err := r.deps.Files.DeleteProfilePhotosKind(ctx, domain.PeerTypeUser, owner, kind, []int64{current.ID}); err != nil {
			return false, err
		}
		r.invalidateRPCProjectionForUser(owner)
		if r.deps.Users != nil {
			if self, err := r.deps.Users.Self(ctx, owner); err == nil {
				r.pushSelfPhotoUpdate(ctx, self)
			}
		}
	}
	return true, nil
}

// BotAPISetBusinessAccountGiftSettings is setBusinessAccountGiftSettings
// (can_change_gift_settings): the gift button and the accepted gift types.
func (r *Router) BotAPISetBusinessAccountGiftSettings(ctx context.Context, botID int64, connectionID string, showGiftButton bool, accepted domain.BotAPIAcceptedGiftTypes) (bool, error) {
	conn, err := r.businessConnectionWithRight(ctx, botID, connectionID, func(x domain.BusinessBotRights) bool { return x.ChangeGiftSettings })
	if err != nil {
		return false, err
	}
	ownerCtx := botAPIAdminContext(ctx, conn.OwnerUserID)
	current, err := r.onAccountGetGlobalPrivacySettings(ownerCtx)
	if err != nil {
		return false, err
	}
	next := *current
	next.DisplayGiftsButton = showGiftButton
	next.SetDisallowedGifts(tg.DisallowedGiftsSettings{
		DisallowUnlimitedStargifts:    !accepted.UnlimitedGifts,
		DisallowLimitedStargifts:      !accepted.LimitedGifts,
		DisallowUniqueStargifts:       !accepted.UniqueGifts,
		DisallowPremiumGifts:          !accepted.PremiumSubscription,
		DisallowStargiftsFromChannels: !accepted.GiftsFromChannels,
	})
	if _, err := r.onAccountSetGlobalPrivacySettings(ownerCtx, next); err != nil {
		return false, err
	}
	return true, nil
}
