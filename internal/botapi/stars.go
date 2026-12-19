package botapi

import (
	"context"
	"net/http"
	"strconv"

	"telesrv/internal/domain"
)

// Bot API wave 2 "profile": getMyStarBalance, getStarTransactions and
// createInvoiceLink (stars_invoice_link.go). Read-only over the bot's wallet:
// Stars move only through invoice settlement and refundStarPayment.

// StarsGatewayService carries the bot wallet reads. Optional surface.
type StarsGatewayService interface {
	BotAPIGetMyStarBalance(ctx context.Context, botID int64) (int64, error)
	BotAPIGetStarTransactions(ctx context.Context, botID int64, offset, limit int) ([]domain.BotStarsLedgerEntry, []domain.User, error)
}

// getMyStarBalance answers a StarAmount ({"amount": N}); telesrv has no
// fractional nanostar amounts.
func (h *handler) getMyStarBalance(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(StarsGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	balance, err := gateway.BotAPIGetMyStarBalance(r.Context(), botID)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"amount": balance})
}

// getStarTransactions answers StarTransactions, oldest first. offset is the
// number of transactions to skip (>= 0), limit 1..100 (default 100), both
// clamped like Client.cpp process_get_star_transactions_query.
func (h *handler) getStarTransactions(w http.ResponseWriter, r *http.Request, botID int64) {
	gateway, ok := h.gateway.(StarsGatewayService)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "METHOD_NOT_FOUND")
		return
	}
	values, err := requestValues(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	offset := int(tdInteger(values["offset"], 0, 0, 1<<31-1))
	limit := int(tdInteger(values["limit"], 100, 1, 100))
	entries, users, err := gateway.BotAPIGetStarTransactions(r.Context(), botID, offset, limit)
	if err != nil {
		writeGatewayError(w, err)
		return
	}
	byID := make(map[int64]domain.User, len(users))
	for _, u := range users {
		byID[u.ID] = u
	}
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		out = append(out, apiStarTransaction(entry, byID))
	}
	writeAPIOK(w, map[string]any{"transactions": out})
}

// apiStarTransaction projects one wallet entry. Incoming entries carry the
// partner as source, outgoing ones (refunds, spends) as receiver; amount is
// always positive, as in Telegram.
func apiStarTransaction(entry domain.BotStarsLedgerEntry, users map[int64]domain.User) map[string]any {
	amount := entry.Amount
	if amount < 0 {
		amount = -amount
	}
	id := entry.ChargeID
	if id == "" {
		id = "wallet-" + strconv.FormatInt(entry.ID, 10)
	}
	out := map[string]any{"id": id, "amount": amount, "date": entry.Date}
	partner := map[string]any{"type": "other"}
	if user, ok := users[entry.PeerUserID]; ok && entry.PeerUserID > 0 {
		switch entry.Reason {
		case domain.StarsReasonBotInvoice, domain.StarsReasonBotRefund:
			partner = map[string]any{"type": "user", "transaction_type": "invoice_payment", "user": apiUser(user)}
			if entry.Payload != "" {
				partner["invoice_payload"] = entry.Payload
			}
		case domain.StarsReasonBotSubscription: // wave3-money
			partner = map[string]any{"type": "user", "transaction_type": "invoice_payment", "user": apiUser(user),
				"subscription_period": domain.StarsSubscriptionPeriod}
			if entry.Payload != "" {
				partner["invoice_payload"] = entry.Payload
			}
		case domain.StarsReasonPaidMedia: // wave3-paidmedia
			partner = map[string]any{"type": "user", "user": apiUser(user)}
			apiPaidMediaTransactionPartner(partner, entry)
		case domain.StarsReasonGift, domain.StarsReasonBotSpend:
			partner = map[string]any{"type": "user", "transaction_type": "gift_purchase", "user": apiUser(user)}
		case domain.StarsReasonStarRefCommission: // wave3-affiliate
			partner = apiAffiliateProgramPartner(entry, user)
		}
	}
	apiAttachAffiliateInfo(partner, entry, users) // wave3-affiliate
	if entry.Amount > 0 {
		out["source"] = partner
	} else {
		out["receiver"] = partner
	}
	return out
}
