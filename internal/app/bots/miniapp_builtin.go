package bots

import (
	"context"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Built-in mini apps (internal/miniapps): the @BotFather and @PremiumBot web
// apps opened from the menu button of their chats. This file holds the bots
// side of them: the secret that signs and verifies their launch data, the
// menu button seeding, and the read/claim/invoice helpers of the Premium app.
// The BotFather app needs nothing new here: it calls the same exported
// service functions the chat flow calls (CreateBot, SetBotInfo, ...).

// IsBuiltinMiniAppBot reports whether botUserID is a built-in bot that has a
// mini app.
func IsBuiltinMiniAppBot(botUserID int64) bool {
	return botUserID == domain.BotFatherUserID || botUserID == domain.PremiumBotUserID
}

// EnsureBuiltinWebAppSecret gives a built-in mini app bot a random token
// secret when the seed left it empty. messages.requestWebView signs
// tgWebAppData with <bot_id>:<secret>, so with an empty secret anyone could
// forge launch data for the bot. The secret never becomes a login: system
// accounts are refused by auth.importBotAuthorization (systemUserLoginForbidden)
// and by the Bot API, and no export path hands out a system bot's token.
// Reports whether a new secret was written.
func (s *Service) EnsureBuiltinWebAppSecret(ctx context.Context, botUserID int64) (bool, error) {
	if s == nil || s.bots == nil || !IsBuiltinMiniAppBot(botUserID) {
		return false, domain.ErrBotNotFound
	}
	profile, found, err := s.bots.GetBot(ctx, botUserID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, domain.ErrBotNotFound
	}
	if profile.TokenSecret != "" {
		return false, nil
	}
	secret, err := randomTokenSecret()
	if err != nil {
		return false, err
	}
	if err := s.bots.UpdateBotTokenSecret(ctx, botUserID, secret); err != nil {
		return false, err
	}
	s.invalidateBotReadCaches(ctx, botUserID)
	return true, nil
}

// BuiltinWebAppToken returns the token a built-in mini app bot's launch data
// is signed with. It reads the same (cached) profile messages.requestWebView
// signs with, so the two always agree within a process.
func (s *Service) BuiltinWebAppToken(ctx context.Context, botUserID int64) (string, error) {
	if s == nil || !IsBuiltinMiniAppBot(botUserID) {
		return "", domain.ErrBotNotFound
	}
	profile, found, err := s.botProfile(ctx, botUserID)
	if err != nil {
		return "", err
	}
	if !found || profile.TokenSecret == "" {
		return "", domain.ErrBotNotFound
	}
	return domain.FormatBotToken(botUserID, profile.TokenSecret), nil
}

// SyncBuiltinMenuButton points a built-in bot's menu button at its mini app.
// With a non-empty appURL the button becomes a web_app button (text, appURL)
// through SetBotMenuButton, which also creates the bot's main app; nothing is
// written when it already matches. With an empty appURL a button this server
// set before (its URL path starts with ownedPathPrefix) is reset to the
// default and the main app is marked inactive, so turning the mini apps off
// leaves no "Open" button pointing at a 404. Reports whether anything changed.
func (s *Service) SyncBuiltinMenuButton(ctx context.Context, botUserID int64, text, appURL, ownedPathPrefix string) (bool, error) {
	if s == nil || s.bots == nil || !IsBuiltinMiniAppBot(botUserID) {
		return false, domain.ErrBotNotFound
	}
	profile, found, err := s.bots.GetBot(ctx, botUserID)
	if err != nil {
		return false, err
	}
	if !found {
		return false, domain.ErrBotNotFound
	}
	current := profile.MenuButton
	if appURL != "" {
		want := domain.BotMenuButton{Type: domain.BotMenuButtonWebView, Text: text, URL: appURL}
		if current == want && profile.HasMainApp {
			return false, nil
		}
		if _, err := s.SetBotMenuButton(ctx, botUserID, want); err != nil {
			return false, err
		}
		return true, nil
	}
	if current.Type != domain.BotMenuButtonWebView || !urlPathHasPrefix(current.URL, ownedPathPrefix) {
		return false, nil
	}
	if _, err := s.SetBotMenuButton(ctx, botUserID, domain.BotMenuButton{Type: domain.BotMenuButtonDefault}); err != nil {
		return false, err
	}
	if app, found, err := s.bots.GetMainBotApp(ctx, botUserID); err == nil && found && !app.Inactive && urlPathHasPrefix(app.URL, ownedPathPrefix) {
		app.Inactive = true
		if _, _, err := s.UpsertBotApp(ctx, botUserID, app); err != nil {
			s.log.Warn("builtin mini app: deactivate main app", zap.Int64("bot_user_id", botUserID), zap.Error(err))
		}
	}
	return true, nil
}

func urlPathHasPrefix(raw, prefix string) bool {
	if prefix == "" {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && strings.HasPrefix(u.Path, prefix)
}

// MiniAppUser returns the account a validated mini app launch belongs to.
func (s *Service) MiniAppUser(ctx context.Context, userID int64) (domain.User, bool, error) {
	if s == nil || s.users == nil || userID <= 0 {
		return domain.User{}, false, nil
	}
	return s.users.ByID(ctx, userID)
}

// PremiumPlans returns the buyable Premium plans (enabled and valid), in
// catalog order -- the same list /premium turns into invoices.
func (s *Service) PremiumPlans(ctx context.Context) ([]domain.PremiumPlan, error) {
	if s == nil || s.premium == nil {
		return nil, nil
	}
	plans, err := s.premium.Plans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PremiumPlan, 0, len(plans))
	for _, plan := range plans {
		if plan.Enabled && plan.Valid() {
			out = append(out, plan)
		}
	}
	return out, nil
}

// PremiumEntitlements returns the user's own latest Premium entitlements.
func (s *Service) PremiumEntitlements(ctx context.Context, userID int64, limit int) ([]domain.PremiumEntitlement, error) {
	if s == nil || s.premium == nil || userID <= 0 {
		return nil, nil
	}
	return s.premium.Entitlements(ctx, userID, limit)
}

// starsBalanceReader is the optional balance read of the Stars source
// (app/stars.Service has it); without it the app simply shows no balance.
type starsBalanceReader interface {
	GetBalance(ctx context.Context, userID int64) (domain.StarsBalance, error)
}

// StarsBalance returns the user's Stars balance; ok=false when the server
// has no Stars ledger wired.
func (s *Service) StarsBalance(ctx context.Context, userID int64) (domain.StarsBalance, bool, error) {
	if s == nil || s.stars == nil || userID <= 0 {
		return domain.StarsBalance{}, false, nil
	}
	reader, ok := s.stars.(starsBalanceReader)
	if !ok {
		return domain.StarsBalance{}, false, nil
	}
	balance, err := reader.GetBalance(ctx, userID)
	if err != nil {
		return domain.StarsBalance{}, false, err
	}
	return balance, true, nil
}

// StarsClaimConfig reports the free monthly claim amount and cooldown, and
// whether the claim is configured at all.
func (s *Service) StarsClaimConfig() (int64, time.Duration, bool) {
	if s == nil || s.stars == nil || s.starsMonthlyClaim <= 0 {
		return 0, 0, false
	}
	return s.starsMonthlyClaim, s.starsMonthlyClaimCooldown, true
}

// ClaimMonthlyStars is @premiumbot's /claim as a structured result: the same
// anti-abuse guard first (GuardClaim), then ClaimMonthly, under the same
// per-user lock the chat command runs under, so the chat and the mini app
// cannot race each other into a double first claim.
func (s *Service) ClaimMonthlyStars(ctx context.Context, userID int64) (domain.StarsClaimResult, error) {
	amount, _, ok := s.StarsClaimConfig()
	if !ok || userID <= 0 {
		return domain.StarsClaimResult{Outcome: domain.StarsClaimUnavailable}, nil
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
	mu.Lock()
	defer mu.Unlock()
	if withheld, err := s.stars.GuardClaim(ctx, userID); err == nil && withheld {
		return domain.StarsClaimResult{Outcome: domain.StarsClaimUnavailable, Amount: amount}, nil
	}
	bal, claimed, nextAt, err := s.stars.ClaimMonthly(ctx, userID, amount, s.starsMonthlyClaimCooldown)
	if err != nil {
		return domain.StarsClaimResult{}, err
	}
	out := domain.StarsClaimResult{Outcome: domain.StarsClaimAlreadyClaimed, Amount: amount, Balance: bal.Balance, NextAt: nextAt}
	if claimed {
		out.Outcome = domain.StarsClaimGranted
	}
	return out, nil
}

// SendPremiumInvoice posts the invoice of the plan with the given length into
// the user's chat with @premiumbot -- exactly the message /premium <months>
// sends, so paying it runs the existing Premium checkout. The server has no
// invoice slugs (payments.exportInvoice), so the mini app cannot open the
// payment form itself; it sends the invoice and lets the user pay in the chat.
func (s *Service) SendPremiumInvoice(ctx context.Context, userID int64, months int) error {
	if s == nil || s.messages == nil || userID <= 0 || months <= 0 {
		return domain.ErrPremiumPlanUnavailable
	}
	plans, err := s.PremiumPlans(ctx)
	if err != nil {
		return err
	}
	for _, plan := range plans {
		if plan.Months != months {
			continue
		}
		mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
		mu.Lock()
		defer mu.Unlock()
		if _, ok := s.sendServiceBotReplyResult(ctx, domain.PremiumBotUserID, userID, premiumBotInvoice(plan)); !ok {
			return domain.ErrPremiumFormInvalid
		}
		return nil
	}
	return domain.ErrPremiumPlanUnavailable
}
