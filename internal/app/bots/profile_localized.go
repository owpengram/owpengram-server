package bots

import (
	"context"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Per-language bot texts and default administrator rights: Bot API
// setMyName / setMyDescription / setMyShortDescription with language_code and
// setMyDefaultAdministratorRights, MTProto bots.setBotInfo with lang_code and
// bots.setBot{Group,Broadcast}DefaultAdminRights.

func (s *Service) localizedStore() (store.BotProfileLocalizedStore, error) {
	localized, ok := s.bots.(store.BotProfileLocalizedStore)
	if !ok {
		return nil, domain.ErrBotScopedSettingsUnsupported
	}
	return localized, nil
}

// SetBotInfoForLang sets name / about / description for one language; ""
// is the default (users.first_name, users.about, bots.description). For a
// language an empty value removes its override, as setMyName("", lang) does
// in the Bot API.
func (s *Service) SetBotInfoForLang(ctx context.Context, botUserID int64, langCode string, upd domain.BotInfoUpdate) error {
	lang, ok := domain.NormalizeBotCommandLangCode(langCode)
	if !ok {
		return domain.ErrBotCommandLangCodeInvalid
	}
	if lang == "" {
		_, err := s.SetBotInfo(ctx, botUserID, upd)
		return err
	}
	if upd.SetName {
		upd.Name = strings.TrimSpace(upd.Name)
		if utf8.RuneCountInString(upd.Name) > domain.MaxBotNameLength {
			return domain.ErrBotInfoInvalid
		}
	}
	if upd.SetAbout && utf8.RuneCountInString(upd.About) > domain.MaxBotAboutLen {
		return domain.ErrBotInfoInvalid
	}
	if upd.SetDescription && utf8.RuneCountInString(upd.Description) > domain.MaxBotDescriptionLen {
		return domain.ErrBotInfoInvalid
	}
	if !upd.SetName && !upd.SetAbout && !upd.SetDescription {
		return nil
	}
	localized, err := s.localizedStore()
	if err != nil {
		return err
	}
	if _, err := localized.SetBotLocalizedInfo(ctx, botUserID, lang, upd); err != nil {
		return err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return nil
}

// GetBotInfoForLang returns what users of that language see: the language's
// overrides on top of the defaults. "" (or an unknown language) is the
// default.
func (s *Service) GetBotInfoForLang(ctx context.Context, botUserID int64, langCode string) (domain.BotDisplayInfo, error) {
	name, about, description, err := s.GetBotInfo(ctx, botUserID)
	if err != nil {
		return domain.BotDisplayInfo{}, err
	}
	out := domain.BotDisplayInfo{Name: name, About: about, Description: description}
	lang, ok := domain.NormalizeBotCommandLangCode(langCode)
	if !ok {
		return domain.BotDisplayInfo{}, domain.ErrBotCommandLangCodeInvalid
	}
	if lang == "" {
		return out, nil
	}
	localized, ok := s.bots.(store.BotProfileLocalizedStore)
	if !ok {
		return out, nil
	}
	info, found, err := localized.GetBotLocalizedInfo(ctx, botUserID, lang)
	if err != nil {
		return domain.BotDisplayInfo{}, err
	}
	if found {
		out = out.WithLocalized(info)
	}
	return out, nil
}

// BotLocalizedInfo returns the overrides of one language only.
func (s *Service) BotLocalizedInfo(ctx context.Context, botUserID int64, langCode string) (domain.BotLocalizedInfo, bool, error) {
	lang := domain.BotLangCodeFromClient(langCode)
	if lang == "" {
		return domain.BotLocalizedInfo{}, false, nil
	}
	localized, ok := s.bots.(store.BotProfileLocalizedStore)
	if !ok {
		return domain.BotLocalizedInfo{}, false, nil
	}
	return localized.GetBotLocalizedInfo(ctx, botUserID, lang)
}

// SetBotDefaultAdminRights stores the admin rights the bot asks for when it
// is added to a group (forChannels=false) or a channel.
func (s *Service) SetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool, rights domain.ChannelAdminRights) error {
	if !forChannels {
		// Groups have no posting, editing or direct messages of channels.
		rights.PostMessages = false
		rights.EditMessages = false
		rights.ManageDirectMessages = false
	}
	localized, err := s.localizedStore()
	if err != nil {
		return err
	}
	if _, err := localized.SetBotDefaultAdminRights(ctx, botUserID, forChannels, rights); err != nil {
		return err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return nil
}

// GetBotDefaultAdminRights returns the stored rights; found=false means none.
func (s *Service) GetBotDefaultAdminRights(ctx context.Context, botUserID int64, forChannels bool) (domain.ChannelAdminRights, bool, error) {
	localized, ok := s.bots.(store.BotProfileLocalizedStore)
	if !ok {
		return domain.ChannelAdminRights{}, false, nil
	}
	return localized.GetBotDefaultAdminRights(ctx, botUserID, forChannels)
}
