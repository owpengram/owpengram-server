package rpc

import (
	"context"
	"errors"
	"fmt"

	"telesrv/internal/domain"
)

// BotAPIGiftPremiumSubscription implements Bot API giftPremiumSubscription:
// the bot gifts Premium to a user, paying the plan price in Stars from its own
// wallet (the premium store debits bot_stars_balances for a bot buyer).
//
// star_count must equal the server's current plan price: the bot states what
// it agrees to pay and the server never charges a different amount. requestID
// is the idempotency key; a retry with the same key reuses the issued form and
// the store replays the settled purchase instead of charging twice.
func (r *Router) BotAPIGiftPremiumSubscription(
	ctx context.Context,
	botID, userID int64,
	monthCount int,
	starCount int64,
	message domain.PremiumGiftMessage,
	requestID string,
) (bool, error) {
	if r == nil || r.deps.Premium == nil || r.deps.Users == nil {
		return false, errors.New("PAYMENT_FORM_INVALID")
	}
	bot, found, err := r.deps.Users.ByID(ctx, botID, botID)
	if err != nil {
		return false, err
	}
	if !found || !bot.Bot {
		return false, errors.New("BOT_INVALID")
	}
	recipient, found, err := r.deps.Users.ByID(ctx, botID, userID)
	if err != nil {
		return false, err
	}
	if !found || recipient.ID <= 0 || recipient.ID == botID || recipient.Bot ||
		recipient.Deleted || domain.IsSystemUserID(recipient.ID) {
		return false, errors.New("USER_ID_INVALID")
	}
	if !message.Valid() {
		return false, errors.New("ENTITY_BOUNDS_INVALID")
	}
	plan, err := r.deps.Premium.Plan(ctx, monthCount)
	if err != nil {
		return false, errors.New("MONTH_COUNT_INVALID")
	}
	if plan.AmountStars != starCount {
		return false, errors.New("STAR_COUNT_INVALID")
	}
	now := int(r.clock.Now().Unix())
	form, err := r.deps.Premium.IssuePaymentForm(ctx, domain.PremiumPaymentForm{
		IdempotencyKey:  fmt.Sprintf("botapi-premium:%d:%s", botID, requestID),
		BuyerUserID:     botID,
		Kind:            domain.PremiumPurchaseGift,
		RecipientUserID: recipient.ID,
		Months:          plan.Months,
		DurationDays:    plan.DurationDays,
		AmountStars:     plan.AmountStars,
		PlanVersion:     plan.Version,
		Message:         message,
		IssuedAt:        now,
		ExpiresAt:       now + domain.PremiumPaymentFormTTLSeconds,
	})
	if err != nil {
		if errors.Is(err, domain.ErrPremiumFormInvalid) {
			// Valid() passed above, so an invalid form here is a request_id
			// already used for a different purchase.
			return false, errors.New("IDEMPOTENCY_KEY_INVALID")
		}
		return false, errors.New("PAYMENT_FORM_INVALID")
	}
	result, err := r.deps.Premium.Purchase(ctx, domain.PremiumPurchaseRequest{
		BuyerUserID:     botID,
		FormID:          form.ID,
		Kind:            form.Kind,
		RecipientUserID: form.RecipientUserID,
		Months:          form.Months,
		PlanVersion:     form.PlanVersion,
		Message:         form.Message,
		Date:            now,
	})
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrStarsInsufficient):
			return false, errors.New("BALANCE_TOO_LOW")
		case errors.Is(err, domain.ErrPremiumFormAmountChanged):
			return false, errors.New("STAR_COUNT_INVALID")
		case errors.Is(err, domain.ErrPremiumRecipientInvalid):
			return false, errors.New("USER_ID_INVALID")
		case errors.Is(err, domain.ErrPremiumRecipientRestricted):
			return false, errors.New("USER_PRIVACY_RESTRICTED")
		case errors.Is(err, domain.ErrPremiumGiftSelf):
			return false, errors.New("PREMIUM_GIFT_SELF_INVALID")
		default:
			var active domain.PremiumSubscriptionActiveError
			if errors.As(err, &active) {
				return false, errors.New("PREMIUM_SUBSCRIPTION_ACTIVE")
			}
			return false, errors.New("PAYMENT_FORM_INVALID")
		}
	}
	r.pushPremiumStatusUpdate(ctx, result.User)
	return true, nil
}
