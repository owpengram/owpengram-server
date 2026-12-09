package bots

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

const premiumBotHistoryLimit = 10

// premiumBotInvoicePause spaces out the invoice burst. Desktop clients that
// receive several bot messages within a few milliseconds can leave one of them
// out of the open chat until restart (the message is stored and delivered, but
// tdesktop skips it as "already in blocks"). A short pause avoids that race.
var premiumBotInvoicePause = 400 * time.Millisecond

// pausePremiumBotReply waits premiumBotInvoicePause unless ctx ends first.
func pausePremiumBotReply(ctx context.Context) bool {
	if premiumBotInvoicePause <= 0 {
		return true
	}
	t := time.NewTimer(premiumBotInvoicePause)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func premiumBotHelpText() string {
	return "Buy " + branding.ProductName() + " Premium for yourself or as a gift. All prices are in " + branding.StarsName() + ".\n\n" +
		"/premium - buy Premium for yourself\n" +
		"/status - check your current Premium status\n" +
		"/history - your last Premium purchases\n" +
		"/gift - how to gift Premium to someone\n" +
		"/claim - claim your free monthly " + branding.StarsName() + "\n" +
		"/help - show this message"
}

func premiumBotGiftText() string {
	return "To gift " + branding.ProductName() + " Premium, open the recipient's profile and choose \"Gift Premium\", or use Settings → Premium → Gift Premium in the app. Delivery and payment happen there."
}

// NotifyStarsGrantWithheld satisfies stars.AntiAbuseNotifier: it's called
// once, right after SignUp, when app/stars.Service.GuardStartingGrant
// withheld the new account's starting grant because its device+IP
// fingerprint was already used by another account (see cmd/telesrv, which
// wires starsService.SetAntiAbuseNotifier(botsService)). Sends a one-time
// @premiumbot explanation so a legitimate new user isn't left wondering why
// their balance shows 0 instead of the advertised starting grant.
func (s *Service) NotifyStarsGrantWithheld(ctx context.Context, userID int64) {
	if s == nil || userID <= 0 {
		return
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
	mu.Lock()
	defer mu.Unlock()
	// Deliberately vague about why: naming the device/IP check would just
	// tell a farmer exactly what to change (a VPN, a different phone
	// profile) to get past it next time.
	text := "Your starting " + branding.StarsName() + " bonus isn't available for this account. You can still buy " + branding.StarsName() + " and use every other feature normally."
	s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: text})
}

// respondAsPremium answers a private message to the built-in @premiumbot.
// Unlike @Stickers/@BotFather, this bot has no stateful multi-step flow: the
// server has no invoice-message media type to send a buyable card into a
// chat (that infrastructure doesn't exist here), so every command answers
// with plain text and points at the app's own working Settings -> Premium
// purchase/gift UI rather than pretending to replicate it in chat.
func (s *Service) respondAsPremium(userID int64, msg domain.Message) {
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
	mu.Lock()
	defer mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd, ok := parseBotCommand(strings.TrimSpace(msg.Body))
	if !ok {
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: premiumBotHelpText()})
		return
	}
	switch cmd {
	case "start":
		// Settings → Premium → Subscribe opens this chat with /start <ref>
		// (appconfig premium_bot_username), so answer with the plans to pay.
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: premiumBotHelpText()})
		s.sendPremiumBotInvoices(ctx, userID, 0)
	case "help":
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: premiumBotHelpText()})
	case "premium", "buy":
		months, _ := strconv.Atoi(premiumBotCommandArgument(msg.Body))
		s.sendPremiumBotInvoices(ctx, userID, months)
	case "status":
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: s.premiumBotStatusText(ctx, userID)})
	case "history":
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: s.premiumBotHistoryText(ctx, userID)})
	case "gift":
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: premiumBotGiftText()})
	case "claim":
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: s.premiumBotClaimText(ctx, userID)})
	default:
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: "Unrecognized command. Send /help for a list of commands."})
	}
}

// sendPremiumBotInvoices posts one payable invoice per enabled plan (or only
// the plan of the given length). Paying it is the Premium checkout keyed by
// inputInvoiceMessage, which re-prices it from the current catalog.
func (s *Service) sendPremiumBotInvoices(ctx context.Context, userID int64, months int) {
	if s.premium == nil {
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: s.premiumBotPlansText(ctx)})
		return
	}
	plans, err := s.premium.Plans(ctx)
	if err != nil {
		plans = nil
	}
	sent := 0
	for _, plan := range plans {
		if !plan.Enabled || !plan.Valid() || (months > 0 && plan.Months != months) {
			continue
		}
		if !pausePremiumBotReply(ctx) {
			return
		}
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, premiumBotInvoice(plan))
		sent++
	}
	if sent == 0 {
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, botReply{Text: s.premiumBotPlansText(ctx)})
	}
}

func premiumBotInvoice(plan domain.PremiumPlan) botReply {
	label := strings.TrimSpace(plan.Label)
	if label == "" {
		label = fmt.Sprintf("%d months", plan.Months)
	}
	invoice := &domain.PremiumInvoice{
		Kind:         domain.PremiumPurchaseSelf,
		Months:       plan.Months,
		DurationDays: plan.DurationDays,
		AmountStars:  plan.AmountStars,
		PlanVersion:  plan.Version,
		Title:        branding.ProductName() + " Premium — " + label,
		Description: fmt.Sprintf("%d days of %s Premium for %d %s.",
			plan.DurationDays, branding.ProductName(), plan.AmountStars, branding.StarsName()),
		StartParam: fmt.Sprintf("buy_%d", plan.Months),
	}
	return botReply{
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindInvoice, PremiumInvoice: invoice},
		ReplyMarkup: &domain.MessageReplyMarkup{
			Type: domain.MessageReplyMarkupInline,
			Inline: [][]domain.MarkupButton{{{
				Type:  domain.MarkupButtonBuy,
				Text:  fmt.Sprintf("Pay %d %s", plan.AmountStars, branding.StarsName()),
				Style: domain.MarkupButtonStyleSuccess,
			}}},
		},
	}
}

// premiumBotCommandArgument returns the text after the command word.
func premiumBotCommandArgument(body string) string {
	body = strings.TrimSpace(body)
	if i := strings.IndexAny(body, " \t\n"); i >= 0 {
		return strings.TrimSpace(body[i+1:])
	}
	return ""
}

func (s *Service) premiumBotPlansText(ctx context.Context) string {
	if s.premium == nil {
		return "Premium plans are not available right now. Please try again later."
	}
	plans, err := s.premium.Plans(ctx)
	if err != nil || len(plans) == 0 {
		return "Premium plans are not available right now. Please try again later."
	}
	var b strings.Builder
	b.WriteString(branding.ProductName() + " Premium plans:\n\n")
	for _, plan := range plans {
		label := strings.TrimSpace(plan.Label)
		if label == "" {
			label = fmt.Sprintf("%d months", plan.Months)
		}
		fmt.Fprintf(&b, "• %s — %d %s\n", label, plan.AmountStars, branding.StarsName())
	}
	b.WriteString("\nSend /premium to buy one of these plans, or gift one from the recipient's profile.")
	return b.String()
}

func (s *Service) premiumBotStatusText(ctx context.Context, userID int64) string {
	if s.users == nil {
		return "Could not check your Premium status right now."
	}
	user, found, err := s.users.ByID(ctx, userID)
	if err != nil || !found {
		return "Could not check your Premium status right now."
	}
	if user.PremiumUntil > 0 && int64(user.PremiumUntil) > s.now().Unix() {
		until := time.Unix(int64(user.PremiumUntil), 0).UTC().Format("2006-01-02")
		return fmt.Sprintf("You have Premium until %s (UTC).", until)
	}
	return "You do not have an active Premium subscription. Send /premium to see available plans."
}

func (s *Service) premiumBotClaimText(ctx context.Context, userID int64) string {
	if s.stars == nil || s.starsMonthlyClaim <= 0 {
		return "The free " + branding.StarsName() + " claim is not available right now."
	}
	// Deliberately worded the same as the "feature not configured" case
	// below: naming the device/IP check would just tell a farmer exactly
	// what to change (a VPN, a different phone profile) to get past it.
	if withheld, err := s.stars.GuardClaim(ctx, userID); err == nil && withheld {
		return "The free " + branding.StarsName() + " claim is not available for this account right now."
	}
	bal, claimed, nextAt, err := s.stars.ClaimMonthly(ctx, userID, s.starsMonthlyClaim, s.starsMonthlyClaimCooldown)
	if err != nil {
		return "Could not process your claim right now. Please try again later."
	}
	if claimed {
		return fmt.Sprintf("You claimed %d %s! Your balance is now %d %s.\n\nNext claim available on %s (UTC).",
			s.starsMonthlyClaim, branding.StarsName(), bal.Balance, branding.StarsName(), nextAt.UTC().Format("2006-01-02"))
	}
	return fmt.Sprintf("You already claimed your free %s. Next claim available on %s (UTC).", branding.StarsName(), nextAt.UTC().Format("2006-01-02"))
}

func (s *Service) premiumBotHistoryText(ctx context.Context, userID int64) string {
	if s.premium == nil {
		return "Purchase history is not available right now."
	}
	entitlements, err := s.premium.Entitlements(ctx, userID, premiumBotHistoryLimit)
	if err != nil {
		return "Could not load your purchase history right now."
	}
	if len(entitlements) == 0 {
		return "You have no Premium purchases yet. Send /premium to see available plans."
	}
	var b strings.Builder
	b.WriteString("Your last Premium entitlements:\n\n")
	for _, e := range entitlements {
		start := time.Unix(int64(e.StartsAt), 0).UTC().Format("2006-01-02")
		fmt.Fprintf(&b, "• %s — %d months, %s, status: %s\n", start, e.Months, string(e.Source), string(e.Status))
	}
	return b.String()
}
