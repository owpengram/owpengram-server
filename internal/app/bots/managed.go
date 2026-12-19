package bots

import (
	"context"
	"strings"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// wave5-managed: managed bots. A user creates a bot through a manager bot
// (bots.createBot with manager_id). The user owns it like any bot made in
// @BotFather; the manager bot may read and replace its token and decide who
// may use it. The manager learns about a new bot, a new token or a new owner
// through updateManagedBot / Update.managed_bot.

// ManagedBotNotifier is the optional RouterHooks capability that delivers
// updateManagedBot (MTProto) and Update.managed_bot (Bot API) to a manager bot.
type ManagedBotNotifier interface {
	NotifyManagedBotUpdated(ctx context.Context, managerBotID, ownerUserID, botUserID int64)
}

func (s *Service) managedBotStore() (store.ManagedBotStore, bool) {
	if s == nil || s.bots == nil {
		return nil, false
	}
	m, ok := s.bots.(store.ManagedBotStore)
	return m, ok
}

// notifyManagedBotUpdated tells the manager of a managed bot that it changed.
func (s *Service) notifyManagedBotUpdated(ctx context.Context, profile domain.BotProfile) {
	if s == nil || profile.Managed.ManagerBotID == 0 || profile.BotUserID == 0 {
		return
	}
	if n, ok := s.hooks.(ManagedBotNotifier); ok {
		n.NotifyManagedBotUpdated(ctx, profile.Managed.ManagerBotID, profile.OwnerUserID, profile.BotUserID)
	}
}

// CreateManagedBot is bots.createBot: ownerUserID creates a bot managed by
// managerBotID, which must have bot_can_manage_bots.
func (s *Service) CreateManagedBot(ctx context.Context, ownerUserID, managerBotID int64, name, username string) (domain.User, error) {
	if s == nil || s.bots == nil || ownerUserID == 0 {
		return domain.User{}, domain.ErrBotManagerInvalid
	}
	manager, found, err := s.botProfile(ctx, managerBotID)
	if err != nil {
		return domain.User{}, err
	}
	if !found || managerBotID == ownerUserID {
		return domain.User{}, domain.ErrBotManagerInvalid
	}
	if !manager.Managed.CanManageBots {
		return domain.User{}, domain.ErrBotManagerPermissionMissing
	}
	u, _, err := s.createBotManagedBy(ctx, ownerUserID, name, username, true, managerBotID)
	if err != nil {
		return domain.User{}, err
	}
	profile, found, err := s.botProfile(ctx, u.ID)
	if err != nil || !found {
		profile = domain.BotProfile{BotUserID: u.ID, OwnerUserID: ownerUserID,
			Managed: domain.ManagedBotSettings{ManagerBotID: managerBotID}}
	}
	s.notifyManagedBotUpdated(ctx, profile)
	return u, nil
}

// SetCanManageBots turns user.bot_can_manage_bots of a bot on or off
// (BotFather "Bot Management", Bot API setMySettings can_manage_bots).
func (s *Service) SetCanManageBots(ctx context.Context, botUserID int64, allowed bool) error {
	m, ok := s.managedBotStore()
	if !ok {
		return domain.ErrBotNotFound
	}
	if botUserID == 0 || domain.IsSystemUserID(botUserID) {
		return domain.ErrBotNotFound
	}
	if err := m.SetBotCanManageBots(ctx, botUserID, allowed); err != nil {
		return err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return nil
}

// managedBotOf returns botUserID's profile when managerBotID manages it.
func (s *Service) managedBotOf(ctx context.Context, managerBotID, botUserID int64) (domain.BotProfile, error) {
	if s == nil || managerBotID == 0 || botUserID == 0 {
		return domain.BotProfile{}, domain.ErrBotNotManaged
	}
	profile, found, err := s.botProfile(ctx, botUserID)
	if err != nil {
		return domain.BotProfile{}, err
	}
	if !found || !profile.ManagedBy(managerBotID) {
		return domain.BotProfile{}, domain.ErrBotNotManaged
	}
	if profile.BotUserID == 0 {
		profile.BotUserID = botUserID
	}
	return profile, nil
}

// ManagedBotToken is bots.exportBotToken / getManagedBotToken /
// replaceManagedBotToken for the manager bot: the current token, or a new one
// when revoke is set (the old token and its sessions stop working).
func (s *Service) ManagedBotToken(ctx context.Context, managerBotID, botUserID int64, revoke bool) (string, error) {
	profile, err := s.managedBotOf(ctx, managerBotID, botUserID)
	if err != nil {
		return "", err
	}
	if revoke {
		return s.rotateBotToken(ctx, profile)
	}
	if strings.TrimSpace(profile.TokenSecret) == "" {
		return "", domain.ErrBotNotManaged
	}
	return domain.FormatBotToken(botUserID, profile.TokenSecret), nil
}

// ManagedBotAccess returns the access settings of a bot the manager manages.
func (s *Service) ManagedBotAccess(ctx context.Context, managerBotID, botUserID int64) (domain.ManagedBotSettings, error) {
	profile, err := s.managedBotOf(ctx, managerBotID, botUserID)
	if err != nil {
		return domain.ManagedBotSettings{}, err
	}
	return profile.Managed.Clone(), nil
}

// SetManagedBotAccess is bots.editAccessSettings / setManagedBotAccessSettings.
// Added users only count when access is restricted; the owner always has
// access and is not stored.
func (s *Service) SetManagedBotAccess(ctx context.Context, managerBotID, botUserID int64, restricted bool, userIDs []int64) error {
	profile, err := s.managedBotOf(ctx, managerBotID, botUserID)
	if err != nil {
		return err
	}
	ids, ok := domain.NormalizeManagedBotAccessUsers(profile.OwnerUserID, userIDs)
	if !ok {
		return domain.ErrManagedBotAccessUsersTooMany
	}
	if !restricted {
		ids = nil
	}
	m, ok := s.managedBotStore()
	if !ok {
		return domain.ErrBotNotManaged
	}
	if err := m.SetManagedBotAccess(ctx, botUserID, restricted, ids); err != nil {
		return err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	s.log.Debug("managed bot access changed", zap.Int64("bot_user_id", botUserID), zap.Bool("restricted", restricted))
	return nil
}
