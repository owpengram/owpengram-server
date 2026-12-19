package rpc

import (
	"context"
	"errors"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// Commands per scope and language and menu buttons per private chat: written
// by bots (bots.setBotCommands scope/lang_code, bots.setBotMenuButton
// user_id, and the Bot API), and shown to each user in botInfo the way
// Telegram picks them (Bot API "Determining list of commands").

// botScopedSettingsService is implemented by app/bots.Service.
type botScopedSettingsService interface {
	SetScopedBotCommands(ctx context.Context, botUserID int64, scope domain.BotCommandScope, langCode string, commands []domain.BotCommand) error
	GetScopedBotCommands(ctx context.Context, botUserID int64, scope domain.BotCommandScope, langCode string) ([]domain.BotCommand, error)
	ResolveBotCommands(ctx context.Context, botUserID int64, buckets []domain.BotCommandBucket) ([]domain.BotCommand, bool, error)
	SetBotUserMenuButton(ctx context.Context, botUserID, userID int64, button domain.BotMenuButton) error
	GetBotUserMenuButton(ctx context.Context, botUserID, userID int64) (domain.BotMenuButton, bool, error)
}

func (r *Router) scopedBots() (botScopedSettingsService, bool) {
	if r.deps.Bots == nil {
		return nil, false
	}
	scoped, ok := r.deps.Bots.(botScopedSettingsService)
	return scoped, ok
}

func langCodeInvalidErr() error { return tgerr.New(400, "LANG_CODE_INVALID") }

func botCommandScopeErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrBotCommandScopeInvalid):
		return peerIDInvalidErr()
	case errors.Is(err, domain.ErrBotCommandLangCodeInvalid):
		return langCodeInvalidErr()
	default:
		return setBotCommandsErr(err)
	}
}

// domainBotCommandScope maps an MTProto botCommandScope* to the domain scope.
func (r *Router) domainBotCommandScope(ctx context.Context, botID int64, in tg.BotCommandScopeClass) (domain.BotCommandScope, error) {
	var scope domain.BotCommandScope
	switch v := in.(type) {
	case nil, *tg.BotCommandScopeDefault:
		return domain.BotCommandScope{Type: domain.BotCommandScopeDefault}, nil
	case *tg.BotCommandScopeUsers:
		return domain.BotCommandScope{Type: domain.BotCommandScopeAllPrivateChats}, nil
	case *tg.BotCommandScopeChats:
		return domain.BotCommandScope{Type: domain.BotCommandScopeAllGroupChats}, nil
	case *tg.BotCommandScopeChatAdmins:
		return domain.BotCommandScope{Type: domain.BotCommandScopeAllChatAdministrators}, nil
	case *tg.BotCommandScopePeer:
		peer, err := r.checkedDomainPeerFromInputPeer(ctx, botID, v.Peer)
		if err != nil {
			return domain.BotCommandScope{}, err
		}
		scope = domain.BotCommandScope{Type: domain.BotCommandScopeChat, Peer: peer}
	case *tg.BotCommandScopePeerAdmins:
		peer, err := r.checkedDomainPeerFromInputPeer(ctx, botID, v.Peer)
		if err != nil {
			return domain.BotCommandScope{}, err
		}
		scope = domain.BotCommandScope{Type: domain.BotCommandScopeChatAdministrators, Peer: peer}
	case *tg.BotCommandScopePeerUser:
		peer, err := r.checkedDomainPeerFromInputPeer(ctx, botID, v.Peer)
		if err != nil {
			return domain.BotCommandScope{}, err
		}
		user, found, err := r.userFromInput(ctx, botID, v.UserID)
		if err != nil {
			return domain.BotCommandScope{}, internalErr()
		}
		if !found {
			return domain.BotCommandScope{}, userIDInvalidErr()
		}
		scope = domain.BotCommandScope{Type: domain.BotCommandScopeChatMember, Peer: peer, UserID: user.ID}
	default:
		return domain.BotCommandScope{}, peerIDInvalidErr()
	}
	if !scope.Valid() {
		return domain.BotCommandScope{}, peerIDInvalidErr()
	}
	return scope, nil
}

// botCommandsTarget resolves (scope, lang_code) of a bots.*BotCommands call;
// isDefault reports the bucket kept on the bot profile.
func (r *Router) botCommandsTarget(ctx context.Context, botID int64, in tg.BotCommandScopeClass, langCode string) (domain.BotCommandScope, string, bool, error) {
	scope, err := r.domainBotCommandScope(ctx, botID, in)
	if err != nil {
		return domain.BotCommandScope{}, "", false, err
	}
	lang, ok := domain.NormalizeBotCommandLangCode(langCode)
	if !ok {
		return domain.BotCommandScope{}, "", false, langCodeInvalidErr()
	}
	return scope, lang, scope.IsDefault() && lang == "", nil
}

// viewerBotLangCode is the two-letter language of the calling client.
func viewerBotLangCode(ctx context.Context) string {
	info, ok := ClientInfoFrom(ctx)
	if !ok {
		return ""
	}
	if lang := domain.BotLangCodeFromClient(info.LangCode); lang != "" {
		return lang
	}
	return domain.BotLangCodeFromClient(info.SystemLangCode)
}

// applyScopedBotSettingsToUserFull puts the commands and menu button the
// viewer should see in its private chat with the bot into userFull.bot_info.
// It runs after the per-(viewer, bot) projection cache because the language
// comes from the calling client.
func (r *Router) applyScopedBotSettingsToUserFull(ctx context.Context, viewerUserID int64, u domain.User, full *tg.UserFull) {
	// wave2-profile: localized texts and default admin rights.
	r.applyBotProfileToUserFull(ctx, viewerUserID, u, full)
	r.applyManagedBotToUserFull(ctx, u, full) // wave5-managed
	if full == nil || !u.Bot || viewerUserID == 0 || viewerUserID == u.ID {
		return
	}
	scoped, ok := r.scopedBots()
	if !ok {
		return
	}
	info, ok := full.GetBotInfo()
	if !ok {
		return
	}
	changed := false
	buckets := domain.BotCommandBucketsForPrivateChat(viewerUserID, viewerBotLangCode(ctx))
	if commands, found, err := scoped.ResolveBotCommands(ctx, u.ID, buckets); err == nil && found {
		info.SetCommands(tgBotCommands(commands))
		changed = true
	}
	if button, found, err := scoped.GetBotUserMenuButton(ctx, u.ID, viewerUserID); err == nil && found {
		info.SetMenuButton(tgBotMenuButton(button))
		changed = true
	}
	if changed {
		full.SetBotInfo(info)
	}
}

// applyScopedBotCommandsToChannelFull does the same for every bot of a group,
// with the group lookup order (chat_member, chat_administrators, chat,
// all_chat_administrators, all_group_chats, default). The slice is replaced,
// never edited in place, because it may be shared with the projection cache.
func (r *Router) applyScopedBotCommandsToChannelFull(ctx context.Context, viewerUserID, channelID int64, isAdmin bool, full *tg.ChannelFull) {
	if full == nil || len(full.BotInfo) == 0 || viewerUserID == 0 || channelID == 0 {
		return
	}
	scoped, ok := r.scopedBots()
	if !ok {
		return
	}
	buckets := domain.BotCommandBucketsForGroup(channelID, viewerUserID, isAdmin, viewerBotLangCode(ctx))
	var out []tg.BotInfo
	for i, info := range full.BotInfo {
		botID, ok := info.GetUserID()
		if !ok || botID == 0 {
			continue
		}
		commands, found, err := scoped.ResolveBotCommands(ctx, botID, buckets)
		if err != nil || !found {
			continue
		}
		if out == nil {
			out = append([]tg.BotInfo(nil), full.BotInfo...)
		}
		out[i].SetCommands(tgBotCommands(commands))
	}
	if out != nil {
		full.BotInfo = out
	}
}

// pushBotMenuButtonToUser tells the user's clients that the menu button of
// their private chat with the bot changed (updateBotMenuButton, no pts).
func (r *Router) pushBotMenuButtonToUser(ctx context.Context, botUserID, userID int64, button domain.BotMenuButton) {
	if botUserID == 0 || userID == 0 {
		return
	}
	r.pushUserMessage(context.WithoutCancel(ctx), userID, "push bot menu button", &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateBotMenuButton{BotID: botUserID, Button: tgBotMenuButton(button)}},
		Date:    int(r.clock.Now().Unix()),
	})
}

// botProfileForViewerMenu swaps in the menu button set for the viewer's
// private chat, if the bot set one, so a menu web view opens that URL.
func (r *Router) botProfileForViewerMenu(ctx context.Context, viewerUserID, botUserID int64, profile domain.BotProfile) domain.BotProfile {
	scoped, ok := r.scopedBots()
	if !ok {
		return profile
	}
	if button, found, err := scoped.GetBotUserMenuButton(ctx, botUserID, viewerUserID); err == nil && found {
		profile.MenuButton = button
	}
	return profile
}
