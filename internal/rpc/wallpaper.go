package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// domainWallpaperFromSetChatWallPaper decodes the wallpaper argument of
// messages.setChatWallPaper: a catalog (gallery) wallpaper, a user-uploaded one (by
// id+access_hash or slug, see resolveUserWallpaper) or inputWallPaperNoFile.
func (r *Router) domainWallpaperFromSetChatWallPaper(ctx context.Context, req *tg.MessagesSetChatWallPaperRequest) (*domain.Wallpaper, error) {
	if req == nil || req.Revert {
		return nil, nil
	}
	input, ok := req.GetWallpaper()
	if !ok {
		return nil, nil
	}
	settings, hasSettings := req.GetSettings()
	return r.domainWallpaperFromInput(ctx, input, settings, hasSettings)
}

func (r *Router) domainWallpaperFromInput(ctx context.Context, input tg.InputWallPaperClass, settings tg.WallPaperSettings, hasSettings bool) (*domain.Wallpaper, error) {
	switch in := input.(type) {
	case *tg.InputWallPaperNoFile:
		wp := &domain.Wallpaper{ID: in.ID, NoFile: true}
		if hasSettings {
			wp.Settings = domainWallpaperSettings(settings)
		}
		return wp, nil
	case *tg.InputWallPaper, *tg.InputWallPaperSlug:
		found, gallery, ok, err := r.lookupCatalogWallPaper(ctx, input)
		if err != nil {
			return nil, err
		}
		if ok && gallery != nil && gallery.Kind == domain.GalleryWallpaperImage {
			// An operator-uploaded gallery image travels with its document
			// snapshot, like a user-uploaded wallpaper, so the chat keeps it
			// whatever happens to the gallery.
			var override *domain.WallpaperSettings
			if hasSettings {
				converted := domainWallpaperSettings(settings)
				override = &converted
			}
			return gallery.ChatWallpaper(override), nil
		}
		if ok {
			wp := domainWallpaperFromTG(found)
			if wp == nil {
				return nil, tgerr400("WALLPAPER_INVALID")
			}
			if hasSettings {
				wp.Settings = domainWallpaperSettings(settings)
			}
			return wp, nil
		}
		uploaded, ok, err := r.resolveUserWallpaper(ctx, input)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, tgerr400("WALLPAPER_INVALID")
		}
		var override *domain.WallpaperSettings
		if hasSettings {
			converted := domainWallpaperSettings(settings)
			override = &converted
		}
		return uploaded.ChatWallpaper(override), nil
	default:
		return nil, inputConstructorInvalidErr()
	}
}

func domainWallpaperFromTG(input tg.WallPaperClass) *domain.Wallpaper {
	switch wp := input.(type) {
	case *tg.WallPaperNoFile:
		out := &domain.Wallpaper{
			ID:       wp.ID,
			NoFile:   true,
			Default:  wp.Default,
			Dark:     wp.Dark,
			Settings: domainWallpaperSettingsFromOptional(wp.GetSettings()),
		}
		return out
	case *tg.WallPaper:
		out := &domain.Wallpaper{
			ID:         wp.ID,
			AccessHash: wp.AccessHash,
			Slug:       wp.Slug,
			Default:    wp.Default,
			Pattern:    wp.Pattern,
			Dark:       wp.Dark,
			Settings:   domainWallpaperSettingsFromOptional(wp.GetSettings()),
		}
		return out
	default:
		return nil
	}
}

func tgWallpaper(wp *domain.Wallpaper) tg.WallPaperClass {
	if wp == nil {
		return nil
	}
	if wp.NoFile {
		out := &tg.WallPaperNoFile{ID: wp.ID}
		out.SetDefault(wp.Default)
		out.SetDark(wp.Dark)
		if !wp.Settings.Empty() {
			out.SetSettings(tgWallpaperSettings(wp.Settings))
		}
		return out
	}
	if wp.Document != nil && wp.Document.ID != 0 {
		// A user-uploaded wallpaper carries its own document snapshot.
		out := &tg.WallPaper{
			ID:         wp.ID,
			AccessHash: wp.AccessHash,
			Slug:       wp.Slug,
			Document:   tgDocument(*wp.Document),
		}
		out.SetDefault(wp.Default)
		out.SetPattern(wp.Pattern)
		out.SetDark(wp.Dark)
		if !wp.Settings.Empty() {
			out.SetSettings(tgWallpaperSettings(wp.Settings))
		}
		return out
	}
	if wp.ID != 0 && wp.AccessHash != 0 {
		if found, ok := tdesktop.LookupWallPaper(&tg.InputWallPaper{ID: wp.ID, AccessHash: wp.AccessHash}); ok {
			return tgWallpaperWithSettings(found, wp.Settings)
		}
	}
	if wp.Slug != "" {
		if found, ok := tdesktop.LookupWallPaper(&tg.InputWallPaperSlug{Slug: wp.Slug}); ok {
			return tgWallpaperWithSettings(found, wp.Settings)
		}
	}
	out := &tg.WallPaperNoFile{ID: wp.ID}
	out.SetDefault(wp.Default)
	out.SetDark(wp.Dark)
	if !wp.Settings.Empty() {
		out.SetSettings(tgWallpaperSettings(wp.Settings))
	}
	return out
}

func tgWallpaperWithSettings(input tg.WallPaperClass, settings domain.WallpaperSettings) tg.WallPaperClass {
	switch wp := input.(type) {
	case *tg.WallPaperNoFile:
		out := *wp
		if !settings.Empty() {
			out.SetSettings(tgWallpaperSettings(settings))
		}
		return &out
	case *tg.WallPaper:
		out := *wp
		if !settings.Empty() {
			out.SetSettings(tgWallpaperSettings(settings))
		}
		return &out
	default:
		return input
	}
}

func domainWallpaperSettingsFromOptional(settings tg.WallPaperSettings, ok bool) domain.WallpaperSettings {
	if !ok {
		return domain.WallpaperSettings{}
	}
	return domainWallpaperSettings(settings)
}

func domainWallpaperSettings(in tg.WallPaperSettings) domain.WallpaperSettings {
	out := domain.WallpaperSettings{
		Blur:   in.Blur || in.GetBlur(),
		Motion: in.Motion || in.GetMotion(),
	}
	if v, ok := in.GetBackgroundColor(); ok {
		out.HasBackgroundColor = true
		out.BackgroundColor = v
	} else if in.BackgroundColor != 0 {
		out.HasBackgroundColor = true
		out.BackgroundColor = in.BackgroundColor
	}
	if v, ok := in.GetSecondBackgroundColor(); ok {
		out.HasSecondBackgroundColor = true
		out.SecondBackgroundColor = v
	} else if in.SecondBackgroundColor != 0 {
		out.HasSecondBackgroundColor = true
		out.SecondBackgroundColor = in.SecondBackgroundColor
	}
	if v, ok := in.GetThirdBackgroundColor(); ok {
		out.HasThirdBackgroundColor = true
		out.ThirdBackgroundColor = v
	} else if in.ThirdBackgroundColor != 0 {
		out.HasThirdBackgroundColor = true
		out.ThirdBackgroundColor = in.ThirdBackgroundColor
	}
	if v, ok := in.GetFourthBackgroundColor(); ok {
		out.HasFourthBackgroundColor = true
		out.FourthBackgroundColor = v
	} else if in.FourthBackgroundColor != 0 {
		out.HasFourthBackgroundColor = true
		out.FourthBackgroundColor = in.FourthBackgroundColor
	}
	if v, ok := in.GetIntensity(); ok {
		out.HasIntensity = true
		out.Intensity = v
	} else if in.Intensity != 0 {
		out.HasIntensity = true
		out.Intensity = in.Intensity
	}
	if v, ok := in.GetRotation(); ok {
		out.HasRotation = true
		out.Rotation = v
	} else if in.Rotation != 0 {
		out.HasRotation = true
		out.Rotation = in.Rotation
	}
	if v, ok := in.GetEmoticon(); ok {
		out.HasEmoticon = true
		out.Emoticon = v
	} else if in.Emoticon != "" {
		out.HasEmoticon = true
		out.Emoticon = in.Emoticon
	}
	return out
}

func tgWallpaperSettings(in domain.WallpaperSettings) tg.WallPaperSettings {
	var out tg.WallPaperSettings
	out.SetBlur(in.Blur)
	out.SetMotion(in.Motion)
	if in.HasBackgroundColor {
		out.SetBackgroundColor(in.BackgroundColor)
	}
	if in.HasSecondBackgroundColor {
		out.SetSecondBackgroundColor(in.SecondBackgroundColor)
	}
	if in.HasThirdBackgroundColor {
		out.SetThirdBackgroundColor(in.ThirdBackgroundColor)
	}
	if in.HasFourthBackgroundColor {
		out.SetFourthBackgroundColor(in.FourthBackgroundColor)
	}
	if in.HasIntensity {
		out.SetIntensity(in.Intensity)
	}
	if in.HasRotation {
		out.SetRotation(in.Rotation)
	}
	if in.HasEmoticon {
		out.SetEmoticon(in.Emoticon)
	}
	return out
}

func tgUpdatePeerWallpaper(peer domain.Peer, wallpaper *domain.Wallpaper) *tg.UpdatePeerWallpaper {
	update := &tg.UpdatePeerWallpaper{Peer: tgPeer(peer)}
	if wp := tgWallpaper(wallpaper); wp != nil {
		update.SetWallpaper(wp)
	}
	return update
}

// tgMessageActionSetChatWallPaper projects a private-chat wallpaper service
// message. A malformed snapshot degrades to messageActionEmpty instead of
// encoding a nil required wallpaper.
func tgMessageActionSetChatWallPaper(action *domain.MessageChatWallpaperAction) tg.MessageActionClass {
	if action == nil {
		return &tg.MessageActionEmpty{}
	}
	wallpaper := action.Wallpaper
	wp := tgWallpaper(&wallpaper)
	if wp == nil {
		return &tg.MessageActionEmpty{}
	}
	out := &tg.MessageActionSetChatWallPaper{Wallpaper: wp}
	out.SetSame(action.Same)
	out.SetForBoth(action.ForBoth)
	return out
}

// tgUpdatePrivatePeerWallpaper is the viewer's own side of a private chat
// wallpaper: wallpaper_overridden tells the client the other side forced it.
func tgUpdatePrivatePeerWallpaper(peerUserID int64, state domain.PrivateChatWallpaperState) *tg.UpdatePeerWallpaper {
	update := tgUpdatePeerWallpaper(domain.Peer{Type: domain.PeerTypeUser, ID: peerUserID}, state.Wallpaper)
	if state.Wallpaper != nil && state.Overridden {
		update.SetWallpaperOverridden(true)
	}
	return update
}
