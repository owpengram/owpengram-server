package botapi

import "net/http"

// TELESRV_MONETIZATION_ENABLED=false: the Bot API methods that charge,
// spend or sell Stars are refused with 400 "Bad Request:
// MONETIZATION_DISABLED", like the MTProto payment methods. Reading a bot's
// balance and transactions, refunds and answering queries stay available.
var monetizationRefusedMethods = map[string]struct{}{
	"sendinvoice":                      {},
	"createinvoicelink":                {},
	"sendpaidmedia":                    {},
	"sendgift":                         {},
	"giftpremiumsubscription":          {},
	"upgradegift":                      {},
	"transfergift":                     {},
	"convertgifttostars":               {},
	"transferbusinessaccountstars":     {},
	"createchatsubscriptioninvitelink": {},
}

// WithMonetizationEnabled sets TELESRV_MONETIZATION_ENABLED (default true).
func WithMonetizationEnabled(enabled bool) Option {
	return func(h *handler) {
		h.monetizationDisabled = !enabled
	}
}

// refuseMonetization answers a refused method and reports whether it did.
func (h *handler) refuseMonetization(w http.ResponseWriter, method string) bool {
	if !h.monetizationDisabled {
		return false
	}
	if _, refused := monetizationRefusedMethods[method]; !refused {
		return false
	}
	writeAPIError(w, http.StatusBadRequest, "MONETIZATION_DISABLED")
	return true
}
