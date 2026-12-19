package rpc

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"telesrv/internal/domain"
)

// wave4-misc: setMySettings, the settings BotFather edits, changed by the bot
// itself. On this server inline mode is on exactly when the placeholder is
// set, so turning it on without a placeholder uses BotFather's default.

// botAPIDefaultInlinePlaceholder is BotFather's "Turn on" placeholder.
const botAPIDefaultInlinePlaceholder = "Search..."

type botAPISettingsWriter interface {
	SetInlineGeo(ctx context.Context, botUserID int64, enabled bool) (int, error)
	SetJoinGroups(ctx context.Context, botUserID int64, allow bool) (int, error)
	SetPrivacy(ctx context.Context, botUserID int64, enabled bool) (int, error)
	SetInlineFeedbackPermille(ctx context.Context, botUserID int64, permille int) error
}

// BotAPISetMySettings implements setMySettings. Every value is checked
// before anything changes.
func (r *Router) BotAPISetMySettings(ctx context.Context, botID int64, settings domain.BotAPIMySettings) (bool, error) {
	if r == nil || botID == 0 || r.deps.Bots == nil {
		return false, errors.New("BOT_INVALID")
	}
	writer, ok := r.deps.Bots.(botAPISettingsWriter)
	if !ok {
		return false, errors.New("METHOD_NOT_FOUND")
	}
	profile, found, err := r.deps.Bots.BotInfo(ctx, botID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, errors.New("BOT_INVALID")
	}
	permille := -1
	if d := settings.InlineFeedbackShareDenominator; d != nil {
		switch *d {
		case 0:
			permille = 0
		case 1, 10, 100, 1000:
			permille = 1000 / *d
		default:
			return false, errors.New("BOTAPI_INLINE_FEEDBACK_DENOMINATOR_INVALID")
		}
	}
	placeholder := profile.InlinePlaceholder
	inline := placeholder != ""
	if settings.SupportsInlineQueries != nil {
		inline = *settings.SupportsInlineQueries
	}
	if settings.InlineQueryPlaceholder != nil {
		placeholder = strings.TrimSpace(*settings.InlineQueryPlaceholder)
		if utf8.RuneCountInString(placeholder) > domain.MaxBotInlinePlaceholderLen {
			return false, errors.New("BOTAPI_INLINE_PLACEHOLDER_TOO_LONG")
		}
	}
	switch {
	case !inline:
		placeholder = ""
	case placeholder == "":
		placeholder = botAPIDefaultInlinePlaceholder
	}
	if placeholder != profile.InlinePlaceholder {
		if _, err := r.deps.Bots.SetInlinePlaceholder(ctx, botID, placeholder); err != nil {
			return false, err
		}
	}
	if v := settings.NeedsInlineQueryLocation; v != nil && *v != profile.InlineGeo {
		if _, err := writer.SetInlineGeo(ctx, botID, *v); err != nil {
			return false, err
		}
	}
	if permille >= 0 {
		if err := writer.SetInlineFeedbackPermille(ctx, botID, permille); err != nil {
			return false, err
		}
	}
	if v := settings.CanJoinGroups; v != nil && *v == profile.Nochats {
		if _, err := writer.SetJoinGroups(ctx, botID, *v); err != nil {
			return false, err
		}
	}
	if v := settings.CanReadAllGroupMessages; v != nil && *v != profile.ChatHistory {
		if _, err := writer.SetPrivacy(ctx, botID, !*v); err != nil {
			return false, err
		}
	}
	if v := settings.SupportsJoinRequestQueries; v != nil && *v != profile.JoinRequestQueries { // wave5-joinq
		if err := r.botAPISetJoinRequestQueries(ctx, botID, *v); err != nil {
			return false, err
		}
	}
	if v := settings.SupportsGuestQueries; v != nil && *v != profile.GuestChat { // wave5-guest
		if err := r.setBotGuestChat(ctx, botID, *v); err != nil {
			return false, err
		}
	}
	if v := settings.CanManageBots; v != nil && *v != profile.Managed.CanManageBots { // wave5-managed
		managed, ok := r.managedBots()
		if !ok {
			return false, errors.New("METHOD_NOT_FOUND")
		}
		if err := managed.SetCanManageBots(ctx, botID, *v); err != nil {
			return false, err
		}
		r.invalidateRPCProjectionForUser(botID)
	}
	return true, nil
}
