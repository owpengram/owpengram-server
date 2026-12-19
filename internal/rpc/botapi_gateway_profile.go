package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": the bot's own name / description / short
// description per language, default administrator rights and profile photo
// (setMy* / getMy* / setMyProfilePhoto / removeMyProfilePhoto), and the
// MTProto side that shows them to users.

// botProfileLocalizedService is implemented by app/bots.Service.
type botProfileLocalizedService interface {
	SetBotInfoForLang(ctx context.Context, botUserID int64, langCode string, upd domain.BotInfoUpdate) error
	GetBotInfoForLang(ctx context.Context, botUserID int64, langCode string) (domain.BotDisplayInfo, error)
	BotLocalizedInfo(ctx context.Context, botUserID int64, langCode string) (domain.BotLocalizedInfo, bool, error)
	SetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool, rights domain.ChannelAdminRights) error
	GetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool) (domain.ChannelAdminRights, bool, error)
}

func (r *Router) botProfileLocalized() (botProfileLocalizedService, bool) {
	if r.deps.Bots == nil {
		return nil, false
	}
	svc, ok := r.deps.Bots.(botProfileLocalizedService)
	return svc, ok
}

// botProfileErr maps the bot service errors onto the Bot API markers.
func botProfileErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrBotCommandLangCodeInvalid):
		return errors.New("LANG_CODE_INVALID")
	case errors.Is(err, domain.ErrBotInfoInvalid):
		return errors.New("BOT_INFO_INVALID")
	case errors.Is(err, domain.ErrBotLocalizedLimit):
		return errors.New("LANG_CODE_INVALID")
	case errors.Is(err, domain.ErrBotNotFound):
		return errors.New("BOT_INVALID")
	case errors.Is(err, domain.ErrBotScopedSettingsUnsupported):
		return errors.New("METHOD_NOT_FOUND")
	default:
		return err
	}
}

// BotAPISetMyInfo implements setMyName / setMyDescription /
// setMyShortDescription (one field set in upd) for one language ("" =
// default).
func (r *Router) BotAPISetMyInfo(ctx context.Context, botID int64, langCode string, upd domain.BotInfoUpdate) error {
	svc, ok := r.botProfileLocalized()
	if !ok {
		return errors.New("METHOD_NOT_FOUND")
	}
	if err := svc.SetBotInfoForLang(ctx, botID, langCode, upd); err != nil {
		return botProfileErr(err)
	}
	r.invalidateChannelFullBotInfoCache()
	r.invalidateRPCProjectionForUser(botID)
	r.forgetLocalizedBotNames(botID) // wave3-small
	return nil
}

// BotAPIGetMyInfo implements getMyName / getMyDescription /
// getMyShortDescription: the language's value, or the default when the
// language has none.
func (r *Router) BotAPIGetMyInfo(ctx context.Context, botID int64, langCode string) (domain.BotDisplayInfo, error) {
	svc, ok := r.botProfileLocalized()
	if !ok {
		return domain.BotDisplayInfo{}, errors.New("METHOD_NOT_FOUND")
	}
	info, err := svc.GetBotInfoForLang(ctx, botID, langCode)
	if err != nil {
		return domain.BotDisplayInfo{}, botProfileErr(err)
	}
	return info, nil
}

// BotAPISetMyDefaultAdminRights implements setMyDefaultAdministratorRights.
func (r *Router) BotAPISetMyDefaultAdminRights(ctx context.Context, botID int64, forChannels bool, rights domain.ChannelAdminRights) error {
	svc, ok := r.botProfileLocalized()
	if !ok {
		return errors.New("METHOD_NOT_FOUND")
	}
	if err := svc.SetBotDefaultAdminRights(ctx, botID, forChannels, rights); err != nil {
		return botProfileErr(err)
	}
	r.invalidateRPCProjectionForUser(botID)
	return nil
}

// BotAPIGetMyDefaultAdminRights implements getMyDefaultAdministratorRights;
// nothing stored reads as no rights.
func (r *Router) BotAPIGetMyDefaultAdminRights(ctx context.Context, botID int64, forChannels bool) (domain.ChannelAdminRights, error) {
	svc, ok := r.botProfileLocalized()
	if !ok {
		return domain.ChannelAdminRights{}, nil
	}
	rights, _, err := svc.GetBotDefaultAdminRights(ctx, botID, forChannels)
	if err != nil {
		return domain.ChannelAdminRights{}, botProfileErr(err)
	}
	return rights, nil
}

// botAvatarFromBytes is the part of app/files.Service that turns uploaded
// bytes into an avatar photo without the MTProto chunked upload.
type botAvatarFromBytes interface {
	CreateAvatarFromBytes(ctx context.Context, data []byte, ownerUserID int64) (domain.Photo, error)
	CreateAvatarVideoFromBytes(ctx context.Context, data []byte, ownerUserID int64, videoStartTs float64) (domain.Photo, error)
}

// BotAPISetMyProfilePhoto implements setMyProfilePhoto: a static photo or an
// animated (MPEG4) one from bytes the bot uploaded, set as the bot's current
// profile photo, as photos.uploadProfilePhoto does for the bot itself.
func (r *Router) BotAPISetMyProfilePhoto(ctx context.Context, botID int64, animated bool, data []byte, mainFrameTimestamp float64) error {
	if r.deps.Files == nil {
		return errors.New("METHOD_NOT_FOUND")
	}
	files, ok := r.deps.Files.(botAvatarFromBytes)
	if !ok {
		return errors.New("METHOD_NOT_FOUND")
	}
	if len(data) == 0 {
		return errors.New("PHOTO_INVALID")
	}
	if mainFrameTimestamp < 0 {
		mainFrameTimestamp = 0
	}
	var (
		photo domain.Photo
		err   error
	)
	if animated {
		photo, err = files.CreateAvatarVideoFromBytes(ctx, data, botID, mainFrameTimestamp)
	} else {
		photo, err = files.CreateAvatarFromBytes(ctx, data, botID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrPhotoInvalid) {
			return errors.New("PHOTO_INVALID")
		}
		return err
	}
	if _, found, err := r.deps.Files.SetCurrentProfilePhotoKind(ctx, domain.PeerTypeUser, botID, domain.ProfilePhotoKindProfile, photo.ID, int(r.clock.Now().Unix())); err != nil {
		return err
	} else if !found {
		return errors.New("PHOTO_INVALID")
	}
	r.invalidateRPCProjectionForUser(botID)
	return nil
}

// BotAPIRemoveMyProfilePhoto implements removeMyProfilePhoto: the current
// profile photo is deleted (TDLib deleteProfilePhoto(0)); no photo is fine.
func (r *Router) BotAPIRemoveMyProfilePhoto(ctx context.Context, botID int64) error {
	if r.deps.Files == nil {
		return errors.New("METHOD_NOT_FOUND")
	}
	current, found, err := r.deps.Files.CurrentProfilePhotoKind(ctx, domain.PeerTypeUser, botID, domain.ProfilePhotoKindProfile)
	if err != nil {
		return err
	}
	if found && current.ID != 0 {
		if _, err := r.deps.Files.DeleteProfilePhotosKind(ctx, domain.PeerTypeUser, botID, domain.ProfilePhotoKindProfile, []int64{current.ID}); err != nil {
			return err
		}
	}
	r.invalidateRPCProjectionForUser(botID)
	return nil
}

// applyBotProfileToUserFull shows a bot's localized short description and
// description to a viewer whose client language has them, and the default
// admin rights the bot asks for. Runs after the per-(viewer, bot) projection
// cache because the language comes from the calling client.
func (r *Router) applyBotProfileToUserFull(ctx context.Context, viewerUserID int64, u domain.User, full *tg.UserFull) {
	if full == nil || !u.Bot {
		return
	}
	svc, ok := r.botProfileLocalized()
	if !ok {
		return
	}
	if rights, found, err := svc.GetBotDefaultAdminRights(ctx, u.ID, false); err == nil && found {
		full.SetBotGroupAdminRights(tgChatAdminRights(rights))
	}
	if rights, found, err := svc.GetBotDefaultAdminRights(ctx, u.ID, true); err == nil && found {
		full.SetBotBroadcastAdminRights(tgChatAdminRights(rights))
	}
	if viewerUserID == 0 || viewerUserID == u.ID {
		return
	}
	lang := viewerBotLangCode(ctx)
	if lang == "" {
		return
	}
	localized, found, err := svc.BotLocalizedInfo(ctx, u.ID, lang)
	if err != nil || !found {
		return
	}
	if localized.HasAbout {
		full.SetAbout(localized.About)
	}
	if localized.HasDescription {
		if info, ok := full.GetBotInfo(); ok {
			info.SetDescription(localized.Description)
			full.SetBotInfo(info)
		}
	}
}
