package bots

import (
	"context"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Commands per scope and language, and menu buttons per private chat: the
// Bot API setMyCommands scope/language_code and setChatMenuButton chat_id,
// MTProto bots.setBotCommands scope/lang_code and bots.setBotMenuButton
// user_id. The default bucket (default scope, no language) and the bot-wide
// menu button stay on the bot profile.

func (s *Service) scopedStore() (store.BotScopedStore, error) {
	scoped, ok := s.bots.(store.BotScopedStore)
	if !ok {
		return nil, domain.ErrBotScopedSettingsUnsupported
	}
	return scoped, nil
}

// SetScopedBotCommands replaces the command list of one scope and language;
// an empty list deletes it, so lookups fall back to the broader scopes.
func (s *Service) SetScopedBotCommands(ctx context.Context, botUserID int64, scope domain.BotCommandScope, langCode string, commands []domain.BotCommand) error {
	if !scope.Valid() {
		return domain.ErrBotCommandScopeInvalid
	}
	lang, ok := domain.NormalizeBotCommandLangCode(langCode)
	if !ok {
		return domain.ErrBotCommandLangCodeInvalid
	}
	if scope.IsDefault() && lang == "" {
		_, err := s.SetBotCommands(ctx, botUserID, commands)
		return err
	}
	clean, err := cleanBotCommands(commands)
	if err != nil {
		return err
	}
	scoped, err := s.scopedStore()
	if err != nil {
		return err
	}
	if _, err := scoped.SetBotScopedCommands(ctx, botUserID, domain.BotCommandBucket{Scope: scope.Key(), LangCode: lang}, clean); err != nil {
		return err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return nil
}

// GetScopedBotCommands returns exactly the list stored for that scope and
// language (getMyCommands does not fall back to other scopes).
func (s *Service) GetScopedBotCommands(ctx context.Context, botUserID int64, scope domain.BotCommandScope, langCode string) ([]domain.BotCommand, error) {
	if !scope.Valid() {
		return nil, domain.ErrBotCommandScopeInvalid
	}
	lang, ok := domain.NormalizeBotCommandLangCode(langCode)
	if !ok {
		return nil, domain.ErrBotCommandLangCodeInvalid
	}
	if scope.IsDefault() && lang == "" {
		return s.GetBotCommands(ctx, botUserID)
	}
	scoped, err := s.scopedStore()
	if err != nil {
		return nil, err
	}
	bucket := domain.BotCommandBucket{Scope: scope.Key(), LangCode: lang}
	found, err := scoped.GetBotScopedCommands(ctx, botUserID, []domain.BotCommandBucket{bucket})
	if err != nil {
		return nil, err
	}
	return found[bucket], nil
}

// ResolveBotCommands returns the list of the first bucket, in the given
// lookup order, that has commands set. ok=false means none of the scoped
// buckets is set and the default list on the bot profile applies.
func (s *Service) ResolveBotCommands(ctx context.Context, botUserID int64, buckets []domain.BotCommandBucket) ([]domain.BotCommand, bool, error) {
	scoped, ok := s.bots.(store.BotScopedStore)
	if !ok || len(buckets) == 0 {
		return nil, false, nil
	}
	lookup := make([]domain.BotCommandBucket, 0, len(buckets))
	for _, bucket := range buckets {
		if bucket != domain.DefaultBotCommandBucket {
			lookup = append(lookup, bucket)
		}
	}
	found, err := scoped.GetBotScopedCommands(ctx, botUserID, lookup)
	if err != nil {
		return nil, false, err
	}
	for _, bucket := range buckets {
		if bucket == domain.DefaultBotCommandBucket {
			return nil, false, nil
		}
		if commands, ok := found[bucket]; ok && len(commands) > 0 {
			return commands, true, nil
		}
	}
	return nil, false, nil
}

// SetBotUserMenuButton sets the menu button of one user's private chat with
// the bot; BotMenuButtonDefault removes it, back to the bot-wide button.
func (s *Service) SetBotUserMenuButton(ctx context.Context, botUserID, userID int64, button domain.BotMenuButton) error {
	if userID <= 0 {
		return domain.ErrBotMenuButtonInvalid
	}
	button, err := normalizeBotMenuButton(button)
	if err != nil {
		return err
	}
	scoped, err := s.scopedStore()
	if err != nil {
		return err
	}
	// Unlike the bot-wide button, a per-chat web_app button does not become
	// the bot's main mini app: that one is shared by every user.
	return scoped.SetBotUserMenuButton(ctx, botUserID, userID, button)
}

// GetBotUserMenuButton returns the button set for that user's private chat;
// found=false means none is set and the bot-wide button applies.
func (s *Service) GetBotUserMenuButton(ctx context.Context, botUserID, userID int64) (domain.BotMenuButton, bool, error) {
	scoped, ok := s.bots.(store.BotScopedStore)
	if !ok || userID <= 0 {
		return domain.BotMenuButton{}, false, nil
	}
	return scoped.GetBotUserMenuButton(ctx, botUserID, userID)
}
