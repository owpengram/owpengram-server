package rpc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// onPaymentsGetPremiumGiftCodeOptions answers the Settings -> Premium ->
// Gift storefront: one Stars-denominated option per enabled plan. Fiat/app
// store checkout is not implemented, so every option is Stars-only --
// which DrKLO cannot consume at all, see the client guard below.
func (r *Router) onPaymentsGetPremiumGiftCodeOptions(
	ctx context.Context,
	req *tg.PaymentsGetPremiumGiftCodeOptionsRequest,
) ([]tg.PremiumGiftCodeOption, error) {
	userID, authorized, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if !authorized || userID == 0 {
		return nil, authKeyUnregisteredErr()
	}
	if r.monetizationOff() {
		return []tg.PremiumGiftCodeOption{}, nil
	}
	if r.userIsBot(ctx, userID) {
		return nil, botMethodInvalidErr()
	}
	if r.deps.Premium == nil {
		return []tg.PremiumGiftCodeOption{}, nil
	}
	if req != nil {
		if peer, ok := req.GetBoostPeer(); ok {
			if _, err := r.checkedDomainPeerFromInputPeer(ctx, userID, peer); err != nil {
				return nil, err
			}
			return nil, tgerr.New(400, "BOOST_PEER_INVALID")
		}
	}
	// DrKLO builds its premium tiers from the *fiat* options and treats an
	// "XTR" one only as a companion price of a fiat tier
	// (GiftSheet.updatePremiumTiers skips every XTR option). A Stars-only
	// catalog therefore leaves its tier list empty, and the empty-tier branch
	// re-reads the now-cached options synchronously and calls itself again:
	// GiftSheet.updatePremiumTiers -> BoostRepository.loadGiftOptions ->
	// updatePremiumTiers -> ... until the app dies with StackOverflowError
	// the moment "send a gift" is tapped. Android never shows the section
	// anyway (userFull.disallowed_gifts.disallow_premium_gifts, see
	// users.go), so an empty catalog costs it nothing, while TDesktop keeps
	// consuming the Stars options for its own Gift Premium flow.
	if ClientTypeFrom(ctx) == ClientTypeAndroid {
		return []tg.PremiumGiftCodeOption{}, nil
	}
	plans, err := r.deps.Premium.Plans(ctx)
	if err != nil {
		return nil, internalErr()
	}
	out := make([]tg.PremiumGiftCodeOption, 0, len(plans))
	for _, plan := range plans {
		if !plan.Valid() || !plan.Enabled {
			continue
		}
		out = append(out, tg.PremiumGiftCodeOption{
			Users: 1, Months: plan.Months,
			Currency: domain.PremiumCurrencyStars, Amount: plan.AmountStars,
		})
	}
	return out, nil
}

// premiumPaymentForm serves the Stars checkout form for both self-purchase
// (InputInvoiceStars/InputStorePaymentPremiumSubscription) and gifting
// Premium to a contact (InputInvoicePremiumGiftStars). Called by
// onPaymentsGetPaymentForm's dispatcher in payments_star_gifts.go, which
// owns that TL method since Premium and Star Gift checkout share it.
func (r *Router) premiumPaymentForm(ctx context.Context, userID int64, input tg.InputInvoiceClass) (tg.PaymentsPaymentFormClass, error) {
	if r.userIsBot(ctx, userID) {
		return nil, botMethodInvalidErr()
	}
	if r.deps.Premium == nil {
		return nil, notImplementedErr()
	}
	invoice, err := r.resolvePremiumInvoice(ctx, userID, input)
	if err != nil {
		return nil, err
	}
	recipientID := invoice.RecipientUserID
	if invoice.Kind == domain.PremiumPurchaseSelf {
		recipientID = userID
	}
	now := int(r.clock.Now().Unix())
	form, err := r.deps.Premium.IssuePaymentForm(ctx, domain.PremiumPaymentForm{
		BuyerUserID: userID, Kind: invoice.Kind, RecipientUserID: recipientID,
		Months: invoice.Months, DurationDays: invoice.DurationDays,
		AmountStars: invoice.AmountStars, PlanVersion: invoice.PlanVersion,
		Message: invoice.Message, IssuedAt: now,
		ExpiresAt: now + domain.PremiumPaymentFormTTLSeconds,
	})
	if err != nil {
		return nil, premiumPaymentErr(err)
	}
	botID := r.deps.Premium.BotUserID()
	userIDs := []int64{botID}
	if invoice.Kind == domain.PremiumPurchaseGift {
		userIDs = append(userIDs, recipientID)
	}
	users := r.domainUsersForIDs(ctx, userID, userIDs)
	hasBot := false
	for _, u := range users {
		hasBot = hasBot || u.ID == botID
	}
	if !hasBot {
		if bot, ok := domain.SystemUserByID(domain.PremiumBotUserID); ok {
			users = append(users, bot)
		}
	}
	wireInvoice := tg.Invoice{
		Currency: domain.PremiumCurrencyStars,
		Prices: []tg.LabeledPrice{{
			Label:  invoice.Title,
			Amount: invoice.AmountStars,
		}},
		TermsURL: r.cfg.PremiumTermsURL,
	}
	if invoice.Kind == domain.PremiumPurchaseSelf {
		wireInvoice.SetSubscriptionPeriod(invoice.DurationDays * 24 * 60 * 60)
	}
	description := invoice.Description
	if src, ok := r.deps.ServiceBotCallbacks.(premiumPaidStarsNotices); ok {
		if paid, on := src.PaidStarsForPremium(ctx, userID); on {
			stars := branding.StarsName()
			note := fmt.Sprintf("Paid only with %s you bought: you have %d.", stars, paid)
			if paid < invoice.AmountStars {
				note = fmt.Sprintf("⚠️ Premium is paid only with %s you bought. You have %d of %d: top up first.", stars, paid, invoice.AmountStars)
			}
			description = strings.TrimSpace(description + "\n\n" + note)
		}
	}
	return &tg.PaymentsPaymentFormStars{
		FormID: form.ID, BotID: botID, Title: invoice.Title,
		Description: description, Invoice: wireInvoice,
		Users: tgUsersForViewer(userID, users),
	}, nil
}

// sendPremiumStarsForm settles a checkout form issued by
// premiumPaymentForm: debits Stars, grants (or extends) the recipient's
// Premium entitlement, and pushes an updateUser to their online sessions so
// an already-connected client reflects the new status immediately. Called
// by onPaymentsSendStarsForm's dispatcher in payments_star_gifts.go.
func (r *Router) sendPremiumStarsForm(ctx context.Context, userID, formID int64, input tg.InputInvoiceClass) (tg.PaymentsPaymentResultClass, error) {
	if formID == 0 {
		return nil, formIDEmptyErr()
	}
	if r.deps.Premium == nil {
		return nil, notImplementedErr()
	}
	invoice, err := r.resolvePremiumInvoice(ctx, userID, input)
	if err != nil {
		return nil, err
	}
	recipientID := invoice.RecipientUserID
	if invoice.Kind == domain.PremiumPurchaseSelf {
		recipientID = userID
	}
	result, err := r.deps.Premium.Purchase(ctx, domain.PremiumPurchaseRequest{
		BuyerUserID: userID, FormID: formID, Kind: invoice.Kind,
		RecipientUserID: recipientID, Months: invoice.Months,
		PlanVersion: invoice.PlanVersion, Message: invoice.Message,
		Date: int(r.clock.Now().Unix()),
	})
	if err != nil {
		if errors.Is(err, domain.ErrStarsPaidOnly) {
			if src, ok := r.deps.ServiceBotCallbacks.(premiumPaidStarsNotices); ok {
				price := invoice.AmountStars
				go src.NotifyPaidStarsRequired(context.WithoutCancel(ctx), userID, price)
			}
		}
		return nil, premiumPaymentErr(err)
	}
	r.pushPremiumStatusUpdate(ctx, result.User)
	return &tg.PaymentsPaymentResult{Updates: &tg.Updates{Date: int(r.clock.Now().Unix())}}, nil
}

// premiumPaidStarsNotices is the @PremiumBot side of the paid-only rule
// (bots.Service): the bought-Stars budget for the checkout form and the chat
// message after a refused payment.
type premiumPaidStarsNotices interface {
	PaidStarsForPremium(ctx context.Context, userID int64) (int64, bool)
	NotifyPaidStarsRequired(ctx context.Context, userID, price int64)
}

// resolvePremiumInvoice prices and validates a checkout request; the amount,
// duration and plan version always come from the server's own catalog, never
// from the client.
func (r *Router) resolvePremiumInvoice(
	ctx context.Context,
	userID int64,
	input tg.InputInvoiceClass,
) (domain.PremiumInvoice, error) {
	switch invoice := input.(type) {
	case *tg.InputInvoicePremiumGiftStars:
		if invoice == nil || invoice.Months <= 0 {
			return domain.PremiumInvoice{}, tgerr.New(400, "PREMIUM_GIFT_CODE_INVALID")
		}
		recipient, found, err := r.userFromInput(ctx, userID, invoice.UserID)
		if err != nil {
			return domain.PremiumInvoice{}, internalErr()
		}
		if !found || recipient.ID <= 0 || recipient.ID == userID || recipient.Bot ||
			recipient.Deleted || domain.IsSystemUserID(recipient.ID) {
			if recipient.ID == userID {
				return domain.PremiumInvoice{}, tgerr.New(400, "PREMIUM_GIFT_SELF_INVALID")
			}
			return domain.PremiumInvoice{}, userIDInvalidErr()
		}
		plan, err := r.deps.Premium.Plan(ctx, invoice.Months)
		if err != nil {
			return domain.PremiumInvoice{}, premiumPaymentErr(err)
		}
		message := domain.PremiumGiftMessage{}
		if text, ok := invoice.GetMessage(); ok {
			if len([]rune(text.Text)) > domain.MaxPremiumGiftMessageRunes {
				return domain.PremiumInvoice{}, messageTooLongErr()
			}
			message.Text = text.Text
			message.Entities = domainMessageEntitiesForViewer(userID, text.Entities)
			if len(message.Entities) != len(text.Entities) || !message.Valid() {
				return domain.PremiumInvoice{}, entityBoundsInvalidErr()
			}
		}
		return premiumInvoiceFromPlan(domain.PremiumPurchaseGift, recipient.ID, plan, message), nil

	case *tg.InputInvoiceStars:
		if invoice == nil {
			return domain.PremiumInvoice{}, tgerr.New(400, "INVOICE_INVALID")
		}
		purpose, ok := invoice.Purpose.(*tg.InputStorePaymentPremiumSubscription)
		if !ok || purpose == nil || purpose.Restore {
			return domain.PremiumInvoice{}, tgerr.New(400, "INVOICE_INVALID")
		}
		plans, err := r.deps.Premium.Plans(ctx)
		if err != nil || len(plans) == 0 {
			return domain.PremiumInvoice{}, premiumPaymentErr(domain.ErrPremiumPlanUnavailable)
		}
		// The native store purpose carries no month field. Mirror Telegram's
		// own upgrade bit: map a normal purchase to the shortest enabled
		// catalog plan and an upgrade to the longest.
		plan, ok := nativePremiumSubscriptionPlan(plans, purpose.Upgrade)
		if !ok {
			return domain.PremiumInvoice{}, premiumPaymentErr(domain.ErrPremiumPlanUnavailable)
		}
		return premiumInvoiceFromPlan(domain.PremiumPurchaseSelf, 0, plan, domain.PremiumGiftMessage{}), nil

	case *tg.InputInvoiceMessage:
		// An invoice the built-in Premium bot posted in its chat. Only the
		// plan length is taken from the message; the price and version come
		// from the current catalog.
		if invoice == nil || invoice.MsgID <= 0 || r.deps.Messages == nil {
			return domain.PremiumInvoice{}, messageIDInvalidErr()
		}
		peer, err := r.checkedDomainPeerFromInputPeer(ctx, userID, invoice.Peer)
		if err != nil {
			return domain.PremiumInvoice{}, err
		}
		if peer.Type != domain.PeerTypeUser || peer.ID != r.deps.Premium.BotUserID() {
			return domain.PremiumInvoice{}, tgerr.New(400, "INVOICE_INVALID")
		}
		list, err := r.deps.Messages.GetMessages(ctx, userID, []int{invoice.MsgID})
		if err != nil || len(list.Messages) != 1 {
			return domain.PremiumInvoice{}, messageIDInvalidErr()
		}
		message := list.Messages[0]
		if message.Peer != peer || message.Out || message.Media == nil ||
			message.Media.Kind != domain.MessageMediaKindInvoice ||
			message.Media.PremiumInvoice == nil ||
			message.Media.PremiumInvoice.Kind != domain.PremiumPurchaseSelf {
			return domain.PremiumInvoice{}, tgerr.New(400, "INVOICE_INVALID")
		}
		plan, err := r.deps.Premium.Plan(ctx, message.Media.PremiumInvoice.Months)
		if err != nil {
			return domain.PremiumInvoice{}, premiumPaymentErr(err)
		}
		return premiumInvoiceFromPlan(domain.PremiumPurchaseSelf, 0, plan, domain.PremiumGiftMessage{}), nil
	default:
		return domain.PremiumInvoice{}, notImplementedErr()
	}
}

func nativePremiumSubscriptionPlan(plans []domain.PremiumPlan, upgrade bool) (domain.PremiumPlan, bool) {
	var selected domain.PremiumPlan
	found := false
	for _, plan := range plans {
		if !plan.Valid() || !plan.Enabled {
			continue
		}
		if !found || (!upgrade && plan.Months < selected.Months) ||
			(upgrade && plan.Months > selected.Months) ||
			(plan.Months == selected.Months && plan.Version > selected.Version) {
			selected = plan
			found = true
		}
	}
	return selected, found
}

func premiumInvoiceFromPlan(kind domain.PremiumPurchaseKind, recipientID int64, plan domain.PremiumPlan, message domain.PremiumGiftMessage) domain.PremiumInvoice {
	return domain.PremiumInvoice{
		Kind: kind, RecipientUserID: recipientID,
		Months: plan.Months, DurationDays: plan.DurationDays, AmountStars: plan.AmountStars,
		PlanVersion: plan.Version, Message: message,
		Title:       fmt.Sprintf("%s (%d months)", branding.PremiumName(), plan.Months),
		Description: domain.PremiumPurchaseDescription(kind, plan.Months, recipientID),
	}
}

// tdesktopPremiumPromoCurrency is the currency code of the Premium page
// options. TDesktop only ever sees fiat there from Telegram; for any price
// text starting with U+2B50 (what it prints for "XTR") it swaps the star for
// a drawn icon by replacing it with a NUL char, which paints as a
// missing-glyph box. An unknown code is printed verbatim before the amount
// (two decimals, like cents), so a WORD JOINER (U+2060, invisible) before the
// star keeps that path off and amount*100 reads ⭐250.00. The page only shows
// prices: Subscribe opens the premium bot either way.
const tdesktopPremiumPromoCurrency = "\u2060⭐"

// premiumStarsPeriodOptions lists the enabled plans as subscription options,
// shortest first, for TDesktop's Premium page. bot_url stays empty so the
// Subscribe button falls back to the premium_bot_username flow.
func (r *Router) premiumStarsPeriodOptions(ctx context.Context) []tg.PremiumSubscriptionOption {
	out := []tg.PremiumSubscriptionOption{}
	for _, plan := range r.premiumPeriodPlans(ctx) {
		out = append(out, tg.PremiumSubscriptionOption{
			Months: plan.Months, Currency: tdesktopPremiumPromoCurrency, Amount: plan.AmountStars * 100,
		})
	}
	return out
}

// premiumMobileStarsPeriodOptions lists the enabled plans, shortest first, for
// the OwpenGram Android and iOS Premium pages: currency "XTR" with the amount
// in whole Stars (Telegram's own XTR exponent is 0), and a bot_url per plan:
// a link on this server's own link host to the Premium bot with
// start=buy_<months>. Both clients open bot_url on Subscribe when there is no
// store product (DrKLO's invoice billing; Telegram-iOS without StoreKit, in
// the OwpenGram fork), and both resolve the server's link host as a link of
// this account's own server; the bot answers buy_<months> with that plan's
// Stars invoice. bot_url is never empty: DrKLO parses it and dereferences its
// host.
func (r *Router) premiumMobileStarsPeriodOptions(ctx context.Context, botUsername string) []tg.PremiumSubscriptionOption {
	out := []tg.PremiumSubscriptionOption{}
	if botUsername == "" {
		return out
	}
	for _, plan := range r.premiumPeriodPlans(ctx) {
		out = append(out, tg.PremiumSubscriptionOption{
			Months: plan.Months, Currency: domain.PremiumCurrencyStars, Amount: plan.AmountStars,
			BotURL: r.publicLinkParam(botUsername, "start", fmt.Sprintf("buy_%d", plan.Months)),
		})
	}
	return out
}

// premiumPeriodPlans returns the newest enabled plan of each length, shortest
// first.
func (r *Router) premiumPeriodPlans(ctx context.Context) []domain.PremiumPlan {
	plans, err := r.deps.Premium.Plans(ctx)
	if err != nil {
		return nil
	}
	byMonths := map[int]domain.PremiumPlan{}
	for _, plan := range plans {
		if !plan.Enabled || !plan.Valid() {
			continue
		}
		if prev, ok := byMonths[plan.Months]; !ok || plan.Version > prev.Version {
			byMonths[plan.Months] = plan
		}
	}
	out := make([]domain.PremiumPlan, 0, len(byMonths))
	for _, plan := range byMonths {
		out = append(out, plan)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Months < out[j].Months })
	return out
}

// mobilePremiumStarsOptionsSupported reports whether this mobile client shows
// the Stars period options sensibly. Every OwpenGram Android build is a
// standalone (invoice billing) build: it prints "XTR <n>" and opens bot_url.
// iOS builds before Telegram-iOS 13.5 (OwpenGram O10.1 is 13.2, the only
// public iOS release so far) format an unknown currency as US dollars
// ("$2.50") and leave the button dead without StoreKit, so they keep getting
// no options.
func mobilePremiumStarsOptionsSupported(ctx context.Context) bool {
	switch ClientTypeFrom(ctx) {
	case ClientTypeAndroid:
		return true
	case ClientTypeIOS:
		info, _ := ClientInfoFrom(ctx)
		return appVersionAtLeast(info.AppVersion, 13, 5)
	default:
		return false
	}
}

// appVersionAtLeast compares the leading "major.minor" of an app version
// such as "13.5" or "13.5.1 (31234)".
func appVersionAtLeast(version string, major, minor int) bool {
	version = strings.TrimSpace(version)
	if end := strings.IndexFunc(version, func(c rune) bool { return (c < '0' || c > '9') && c != '.' }); end >= 0 {
		version = version[:end]
	}
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return false
	}
	gotMajor, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	gotMinor, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}
	return gotMajor > major || (gotMajor == major && gotMinor >= minor)
}

func premiumPaymentErr(err error) error {
	switch {
	case err == nil:
		return nil
	case err == domain.ErrPremiumPlanUnavailable:
		return tgerr.New(400, "PREMIUM_PLAN_UNAVAILABLE")
	case err == domain.ErrPremiumRecipientInvalid:
		return userIDInvalidErr()
	case err == domain.ErrPremiumRecipientRestricted:
		return tgerr.New(403, "USER_PRIVACY_RESTRICTED")
	case err == domain.ErrPremiumGiftSelf:
		return tgerr.New(400, "PREMIUM_GIFT_SELF_INVALID")
	case err == domain.ErrPremiumGiftMessageInvalid:
		return entityBoundsInvalidErr()
	case err == domain.ErrPremiumFormExpired:
		return tgerr.New(400, "FORM_EXPIRED")
	case err == domain.ErrPremiumFormInvalid:
		return inputRequestInvalidErr()
	case err == domain.ErrPremiumFormAmountChanged:
		return starsFormAmountMismatchErr()
	case err == domain.ErrPremiumInvoiceAlreadyPaid:
		return tgerr.New(400, "INVOICE_ALREADY_PAID")
	case err == domain.ErrStarsInsufficient, errors.Is(err, domain.ErrStarsPaidOnly):
		return balanceTooLowErr()
	default:
		if until, ok := err.(domain.PremiumSubscriptionActiveError); ok {
			_ = until
			return tgerr.New(400, "PREMIUM_SUBSCRIPTION_ACTIVE")
		}
		return internalErr()
	}
}
