package rpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// wave5-managed: managed bots (https://core.telegram.org/api/bots/managed-bots).
//
//   - bots.checkUsername / bots.createBot: a user creates a bot of their own
//     with a manager bot that has user.bot_can_manage_bots;
//   - messages.sendBotRequestedPeer on a requestPeerTypeCreateBot button posts
//     messageActionManagedBotCreated to the manager bot;
//   - the manager bot alone gets updateManagedBot (and Bot API managed_bot)
//     when a bot it manages is created or gets a new token, and may call
//     bots.exportBotToken, bots.getAccessSettings and bots.editAccessSettings;
//   - userFull.bot_manager_id names the manager of a managed bot;
//   - a restricted managed bot takes messages only from its owner and the
//     users the manager added.

type managedBotService interface {
	CreateManagedBot(ctx context.Context, ownerUserID, managerBotID int64, name, username string) (domain.User, error)
	SetCanManageBots(ctx context.Context, botUserID int64, allowed bool) error
	ManagedBotToken(ctx context.Context, managerBotID, botUserID int64, revoke bool) (string, error)
	ManagedBotAccess(ctx context.Context, managerBotID, botUserID int64) (domain.ManagedBotSettings, error)
	SetManagedBotAccess(ctx context.Context, managerBotID, botUserID int64, restricted bool, userIDs []int64) error
}

func (r *Router) managedBots() (managedBotService, bool) {
	if r == nil || r.deps.Bots == nil {
		return nil, false
	}
	m, ok := r.deps.Bots.(managedBotService)
	return m, ok
}

func managerInvalidErr() error         { return tgerr.New(400, "MANAGER_INVALID") }
func nameInvalidErr() error            { return tgerr.New(400, "NAME_INVALID") }
func usernameSuffixMissingErr() error  { return tgerr.New(400, "USERNAME_SUFFIX_MISSING") }
func usersTooMuchManagedBotErr() error { return tgerr.New(400, "USERS_TOO_MUCH") }

// managedBotUsernameErr maps a username the managed-bot flow refuses.
func managedBotUsernameErr(username string, err error) error {
	if errors.Is(err, domain.ErrBotUsernameInvalid) {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(username, "@")))
		if name != "" && !strings.HasSuffix(name, domain.BotUsernameSuffix) {
			return usernameSuffixMissingErr()
		}
		return usernameInvalidErr()
	}
	if errors.Is(err, domain.ErrUsernameOccupied) {
		return usernameOccupiedErr()
	}
	return botUsernameErr(err)
}

// callerIsBot reports whether the current account is a bot.
func (r *Router) callerIsBot(ctx context.Context, userID int64) (bool, error) {
	if r.deps.Bots == nil || userID == 0 {
		return false, nil
	}
	_, found, err := r.deps.Bots.BotInfo(ctx, userID)
	if err != nil {
		return false, internalErr()
	}
	return found, nil
}

// onManagedBotsCheckUsername is bots.checkUsername: boolTrue when the
// username is free, an RPC error otherwise (USERNAME_INVALID,
// USERNAME_OCCUPIED, USERNAME_SUFFIX_MISSING).
func (r *Router) onManagedBotsCheckUsername(ctx context.Context, userID int64, username string) (bool, error) {
	ok, err := r.deps.Bots.CheckUsername(ctx, userID, username)
	if err != nil {
		return false, managedBotUsernameErr(username, err)
	}
	if !ok {
		return false, usernameOccupiedErr()
	}
	return true, nil
}

// onManagedBotsCreateBot is bots.createBot.
func (r *Router) onManagedBotsCreateBot(ctx context.Context, req *tg.BotsCreateBotRequest) (tg.UserClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	managed, ok := r.managedBots()
	if !ok || req == nil {
		return nil, internalErr()
	}
	if isBot, err := r.callerIsBot(ctx, userID); err != nil {
		return nil, err
	} else if isBot {
		return nil, botMethodInvalidErr()
	}
	if req.ManagerID == nil {
		return nil, managerInvalidErr()
	}
	manager, found, err := r.userFromInput(ctx, userID, req.ManagerID)
	if err != nil || !found || !manager.Bot || manager.Deleted {
		return nil, managerInvalidErr()
	}
	u, err := managed.CreateManagedBot(ctx, userID, manager.ID, req.Name, req.Username)
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrBotManagerInvalid):
		return nil, managerInvalidErr()
	case errors.Is(err, domain.ErrBotManagerPermissionMissing):
		return nil, managerPermissionMissingErr()
	case errors.Is(err, domain.ErrBotNameInvalid):
		return nil, nameInvalidErr()
	case errors.Is(err, domain.ErrBotUsernameInvalid), errors.Is(err, domain.ErrUsernameOccupied):
		return nil, managedBotUsernameErr(req.Username, err)
	default:
		return nil, createBotErr(err)
	}
	return r.withBotProfileFlags(ctx, r.tgUser(u)), nil
}

// onManagedBotsExportBotToken is bots.exportBotToken called by a bot: only
// the manager bot of the target may read or replace its token.
func (r *Router) onManagedBotsExportBotToken(ctx context.Context, managerID int64, req *tg.BotsExportBotTokenRequest) (*tg.BotsExportedBotToken, error) {
	managed, ok := r.managedBots()
	if !ok {
		return nil, botInvalidErr()
	}
	target, found, err := r.userFromInput(ctx, managerID, req.Bot)
	if err != nil || !found || !target.Bot {
		return nil, botInvalidErr()
	}
	token, err := managed.ManagedBotToken(ctx, managerID, target.ID, req.Revoke)
	if err != nil && !(errors.Is(err, domain.ErrBotSessionsNotRevoked) && token != "") {
		return nil, managedBotErr(err)
	}
	return &tg.BotsExportedBotToken{Token: token}, nil
}

func managedBotErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrBotNotManaged), errors.Is(err, domain.ErrBotNotFound):
		return botInvalidErr()
	case errors.Is(err, domain.ErrManagedBotAccessUsersTooMany):
		return usersTooMuchManagedBotErr()
	default:
		return internalErr()
	}
}

// managedBotTarget resolves the bot a manager-only method names.
func (r *Router) managedBotTarget(ctx context.Context, bot tg.InputUserClass) (managedBotService, int64, int64, error) {
	managerID, err := r.callerBotID(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	managed, ok := r.managedBots()
	if !ok || bot == nil {
		return nil, 0, 0, botInvalidErr()
	}
	target, found, err := r.userFromInput(ctx, managerID, bot)
	if err != nil || !found || !target.Bot {
		return nil, 0, 0, botInvalidErr()
	}
	return managed, managerID, target.ID, nil
}

// onManagedBotsGetAccessSettings is bots.getAccessSettings.
func (r *Router) onManagedBotsGetAccessSettings(ctx context.Context, bot tg.InputUserClass) (*tg.BotsAccessSettings, error) {
	managed, managerID, botID, err := r.managedBotTarget(ctx, bot)
	if err != nil {
		return nil, err
	}
	settings, err := managed.ManagedBotAccess(ctx, managerID, botID)
	if err != nil {
		return nil, managedBotErr(err)
	}
	out := &tg.BotsAccessSettings{Restricted: settings.AccessRestricted}
	if settings.AccessRestricted && len(settings.AccessUserIDs) > 0 {
		users := r.tgUsersForIDs(ctx, managerID, settings.AccessUserIDs)
		if users == nil {
			users = []tg.UserClass{}
		}
		out.SetAddUsers(users)
	}
	return out, nil
}

// onManagedBotsEditAccessSettings is bots.editAccessSettings.
func (r *Router) onManagedBotsEditAccessSettings(ctx context.Context, req *tg.BotsEditAccessSettingsRequest) (bool, error) {
	if req == nil {
		return false, botInvalidErr()
	}
	managed, managerID, botID, err := r.managedBotTarget(ctx, req.Bot)
	if err != nil {
		return false, err
	}
	var ids []int64
	if req.Restricted {
		if len(req.AddUsers) > domain.MaxManagedBotAccessUsers+1 {
			return false, usersTooMuchManagedBotErr()
		}
		for _, input := range req.AddUsers {
			u, found, err := r.userFromInput(ctx, managerID, input)
			if err != nil || !found {
				return false, userIDInvalidErr()
			}
			ids = append(ids, u.ID)
		}
	}
	if err := managed.SetManagedBotAccess(ctx, managerID, botID, req.Restricted, ids); err != nil {
		return false, managedBotErr(err)
	}
	r.invalidateRPCProjectionForUser(botID)
	return true, nil
}

// managedBotEventSeq keeps two updates in one clock tick apart.
var managedBotEventSeq atomic.Int64

// NotifyManagedBotUpdated implements bots.ManagedBotNotifier: the manager bot
// alone gets updateManagedBot over MTProto and Update.managed_bot over the
// Bot API, whenever a bot it manages is created or gets a new token.
func (r *Router) NotifyManagedBotUpdated(ctx context.Context, managerBotID, ownerUserID, botUserID int64) {
	if r == nil || managerBotID == 0 || ownerUserID == 0 || botUserID == 0 {
		return
	}
	now := r.clock.Now()
	users := r.tgUsersForIDs(ctx, managerBotID, []int64{ownerUserID, botUserID})
	if users == nil {
		users = []tg.UserClass{}
	}
	r.pushUserMessage(ctx, managerBotID, "push managed bot update", &tg.Updates{
		Updates: []tg.UpdateClass{&tg.UpdateManagedBot{UserID: ownerUserID, BotID: botUserID}},
		Users:   users,
		Chats:   []tg.ChatClass{},
		Date:    int(now.Unix()),
	})
	if !r.enqueueBotAPIEvent(ctx, managerBotID, domain.BotAPIUpdateManagedBot, domain.BotAPIEvent{
		Key:         fmt.Sprintf("managed-bot:%d:%d:%d", botUserID, now.UnixNano(), managedBotEventSeq.Add(1)),
		ActorUserID: ownerUserID,
		Date:        int(now.Unix()),
		ManagedBot:  &domain.BotAPIManagedBotUpdated{BotUserID: botUserID},
	}) {
		r.log.Debug("managed bot update not queued", zap.Int64("manager_bot_id", managerBotID), zap.Int64("bot_user_id", botUserID))
	}
}

// applyManagedBotToUserFull sets userFull.bot_manager_id of a managed bot.
func (r *Router) applyManagedBotToUserFull(ctx context.Context, u domain.User, full *tg.UserFull) {
	if full == nil || !u.Bot || r.deps.Bots == nil {
		return
	}
	profile, found, err := r.deps.Bots.BotInfo(ctx, u.ID)
	if err != nil || !found || profile.Managed.ManagerBotID == 0 {
		return
	}
	full.SetBotManagerID(profile.Managed.ManagerBotID)
}

// managedBotAccessErr refuses a private message to a restricted managed bot
// from a user its manager did not let in.
func (r *Router) managedBotAccessErr(ctx context.Context, senderUserID, recipientUserID int64) error {
	if r == nil || r.deps.Bots == nil || senderUserID == 0 || recipientUserID == 0 || senderUserID == recipientUserID {
		return nil
	}
	profile, found, err := r.deps.Bots.BotInfo(ctx, recipientUserID)
	if err != nil {
		return internalErr()
	}
	if !found || profile.AllowsAccess(senderUserID) {
		return nil
	}
	return userIsBlockedErr()
}

// createdManagedBotMatches checks the bot a user shares on a
// requestPeerTypeCreateBot button: it must be the user's own bot, managed by
// the bot that showed the button.
func (r *Router) createdManagedBotMatches(ctx context.Context, userID, managerBotID int64, peer domain.Peer) (bool, error) {
	if peer.Type != domain.PeerTypeUser || peer.ID == 0 || r.deps.Bots == nil {
		return false, nil
	}
	profile, found, err := r.deps.Bots.BotInfo(ctx, peer.ID)
	if err != nil || !found {
		return false, err
	}
	if profile.BotUserID == 0 {
		profile.BotUserID = peer.ID
	}
	return profile.OwnerUserID == userID && profile.ManagedBy(managerBotID), nil
}
