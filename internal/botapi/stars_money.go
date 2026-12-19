package botapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"telesrv/internal/domain"
)

// Bot API wave 3 "money": createInvoiceLink and Stars subscriptions.

// StarsMoneyService is the optional gateway surface for invoice links and
// subscriptions, reached by type assertion like the other optional services.
type StarsMoneyService interface {
	BotAPICreateInvoiceLink(ctx context.Context, botID int64, link domain.BotInvoiceLink) (string, error)
	BotAPIEditUserStarSubscription(ctx context.Context, botID, userID int64, chargeID string, canceled bool) (bool, error)
}

// dispatchMoney serves the wave 3 money methods. It reports whether method
// was one of them.
func (h *handler) dispatchMoney(w http.ResponseWriter, r *http.Request, botID int64, method string) bool {
	switch method {
	case "createinvoicelink":
		h.createInvoiceLink(w, r, botID)
	case "edituserstarsubscription":
		h.editUserStarSubscription(w, r, botID)
	default:
		return false
	}
	return true
}

func (h *handler) starsMoney(w http.ResponseWriter) (StarsMoneyService, bool) {
	service, ok := h.gateway.(StarsMoneyService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
	}
	return service, ok
}

// createInvoiceLink implements the Bot API method for Telegram Stars (XTR)
// invoices; fiat providers do not exist on this server. Options Telegram
// documents as "ignored for payments in Telegram Stars" (need_*, send_*,
// is_flexible, provider_data) are ignored here too; tips are refused, as
// Telegram does for XTR.
func (h *handler) createInvoiceLink(w http.ResponseWriter, r *http.Request, botID int64) {
	service, ok := h.starsMoney(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if strings.TrimSpace(values["business_connection_id"]) != "" {
		writeAPIError(w, http.StatusBadRequest, "BUSINESS_CONNECTION_INVALID")
		return
	}
	if strings.TrimSpace(values["provider_token"]) != "" {
		writeAPIError(w, http.StatusBadRequest, "PROVIDER_TOKEN_INVALID")
		return
	}
	currency := strings.TrimSpace(values["currency"])
	if currency != domain.PremiumCurrencyStars {
		writeAPIError(w, http.StatusBadRequest, "CURRENCY_INVALID")
		return
	}
	if tip := strings.TrimSpace(values["max_tip_amount"]); tip != "" && tip != "0" {
		writeAPIError(w, http.StatusBadRequest, "INVOICE_MAX_TIP_AMOUNT_INVALID")
		return
	}
	if tips := strings.TrimSpace(values["suggested_tip_amounts"]); tips != "" && tips != "[]" {
		writeAPIError(w, http.StatusBadRequest, "INVOICE_MAX_TIP_AMOUNT_INVALID")
		return
	}
	if strings.TrimSpace(values["prices"]) == "" {
		writeAPIError(w, http.StatusBadRequest, "INVOICE_AMOUNT_INVALID")
		return
	}
	amount, err := invoiceAmount("", values["prices"])
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	link := domain.BotInvoiceLink{
		BotUserID:   botID,
		Title:       values["title"],
		Description: values["description"],
		Payload:     values["payload"],
		Amount:      amount,
		PhotoURL:    strings.TrimSpace(values["photo_url"]),
	}
	if raw := strings.TrimSpace(values["subscription_period"]); raw != "" {
		period, err := strconv.Atoi(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "SUBSCRIPTION_PERIOD_INVALID")
			return
		}
		link.SubscriptionPeriod = period
	}
	link.PhotoSize = apiInt(values["photo_size"], 0)
	link.PhotoWidth = apiInt(values["photo_width"], 0)
	link.PhotoHeight = apiInt(values["photo_height"], 0)
	url, err := service.BotAPICreateInvoiceLink(r.Context(), botID, link)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, url)
}

// applySuccessfulPaymentSubscription adds the Bot API subscription fields of
// successful_payment.
func applySuccessfulPaymentSubscription(out map[string]any, payment *domain.MessagePaymentAction) {
	if payment.SubscriptionUntilDate > 0 {
		out["subscription_expiration_date"] = payment.SubscriptionUntilDate
	}
	if payment.RecurringInit || payment.RecurringUsed {
		out["is_recurring"] = true
	}
	if payment.RecurringInit {
		out["is_first_recurring"] = true
	}
}

// editUserStarSubscription implements the Bot API method: the bot cancels, or
// allows the user to re-enable, the renewal of a subscription it sold.
func (h *handler) editUserStarSubscription(w http.ResponseWriter, r *http.Request, botID int64) {
	service, ok := h.starsMoney(w)
	if !ok {
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	userID, err := strconv.ParseInt(strings.TrimSpace(values["user_id"]), 10, 64)
	if err != nil || userID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "USER_ID_INVALID")
		return
	}
	chargeID := strings.TrimSpace(values["telegram_payment_charge_id"])
	if chargeID == "" {
		writeAPIError(w, http.StatusBadRequest, "CHARGE_ID_INVALID")
		return
	}
	rawCanceled := strings.TrimSpace(values["is_canceled"])
	canceled, err := strconv.ParseBool(rawCanceled)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	done, err := service.BotAPIEditUserStarSubscription(r.Context(), botID, userID, chargeID, canceled)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, done)
}

// Error texts of the money methods, registered without touching the shared
// tables in errors.go (same pattern as errors_chat.go).
var apiMoneyErrorTexts = map[string]apiErrorText{
	"BOTAPI_SUBSCRIPTION_CHANNEL_ONLY": {0, "subscription invite links can be created only in channel chats"},
	"SUBSCRIPTION_PERIOD_INVALID":      {0, "invalid subscription period specified"},
	"SUBSCRIPTION_PRICE_INVALID":       {0, "invalid subscription price specified"},
	"CHARGE_ALREADY_REFUNDED":          {0, "CHARGE_ALREADY_REFUNDED"},
	"PROVIDER_TOKEN_INVALID":           {0, "payment provider token is not supported for payments in Telegram Stars"},
	"INVOICE_MAX_TIP_AMOUNT_INVALID":   {0, "tips are not supported for payments in Telegram Stars"},
	"PHOTO_URL_INVALID":                {0, "wrong HTTP URL specified for the invoice photo"},
}

func init() {
	for marker, entry := range apiMoneyErrorTexts {
		if _, exists := apiErrorTexts[marker]; !exists {
			apiErrorTexts[marker] = entry
		}
	}
}
