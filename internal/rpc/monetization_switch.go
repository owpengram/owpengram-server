package rpc

import (
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// TELESRV_MONETIZATION_ENABLED=false (Config.MonetizationDisabled) makes the
// server messaging-only. The clients hide the paid features from the app
// config (app/help/monetization_switch.go); this side makes sure a modified
// or old client cannot use them either:
//
//   - the money-moving methods below are refused before their handler runs
//     with 400 MONETIZATION_DISABLED. No client special-cases that string,
//     so none of them starts a top-up, retry or upsell flow; tdesktop and
//     Android show it as it is, Web K and iOS as their generic error.
//     (FEATURE_DISABLED is not used: tdesktop answers it in the withdrawal
//     flow by switching to the Fragment withdrawal.)
//   - the option and catalog lists the purchase screens load (Stars top-up
//     and gift options, giveaway options, Premium gift codes, the gift
//     catalog and the resale market) answer empty instead of failing: an
//     error there makes Android re-request in a loop and Web K never opens
//     the popup at all.
//   - per-peer capabilities the clients gate on without any app config key
//     are left out: paid media, paid reactions and the channel Stars wallet
//     in channelFull, prices for paid messages on users and channels, and the
//     gift button.
//   - prices cannot be set: paid messages, priced subscription links and
//     paid media are refused.
//
// Reading stays available: Stars balance, transactions, received gifts and
// their details, so nothing a user owns disappears; it just cannot be spent,
// bought or sold. Declining offers and cancelling subscriptions also work.
var monetizationRefusedMethods = map[string]struct{}{
	"payments.getPaymentForm":                 {},
	"payments.sendPaymentForm":                {},
	"payments.validateRequestedInfo":          {},
	"payments.sendStarsForm":                  {},
	"payments.exportInvoice":                  {},
	"payments.assignAppStoreTransaction":      {},
	"payments.assignPlayMarketTransaction":    {},
	"payments.applyGiftCode":                  {},
	"payments.launchPrepaidGiveaway":          {},
	"payments.fulfillStarsSubscription":       {},
	"payments.upgradeStarGift":                {},
	"payments.transferStarGift":               {},
	"payments.convertStarGift":                {},
	"payments.craftStarGift":                  {},
	"payments.updateStarGiftPrice":            {},
	"payments.updateStarGiftOnchainPrice":     {},
	"payments.sendStarGiftOffer":              {},
	"payments.sendStarGiftOnchainOffer":       {},
	"payments.acceptStarGiftOnchainOffer":     {},
	"payments.buyStarGiftOnchain":             {},
	"payments.depositStarGift":                {},
	"payments.withdrawStarGift":               {},
	"payments.getStarGiftWithdrawalUrl":       {},
	"payments.getStarGiftWithdrawalUrlLegacy": {},
	"payments.getStarsRevenueWithdrawalUrl":   {},
	"payments.withdrawStarsRevenueToWallet":   {},
	"payments.connectStarRefBot":              {},
	"payments.createOnrampSession":            {},
	"payments.getOnrampQuote":                 {},
	"bots.updateStarRefProgram":               {},
	"messages.sendPaidReaction":               {},
}

func monetizationDisabledErr() error {
	return tgerr.New(400, "MONETIZATION_DISABLED")
}

// monetizationOff reports TELESRV_MONETIZATION_ENABLED=false.
func (r *Router) monetizationOff() bool {
	return r != nil && r.cfg.MonetizationDisabled
}

// checkMonetizationRPC runs in the dispatch pipeline next to the frozen
// account gate, before any handler state.
func (r *Router) checkMonetizationRPC(method string) error {
	if !r.monetizationOff() {
		return nil
	}
	if _, refused := monetizationRefusedMethods[method]; refused {
		return monetizationDisabledErr()
	}
	return nil
}

// monetizationPriceErr refuses setting a price (paid messages, subscription
// links, paid media) while monetization is off. A zero price, which turns a
// price off, is always accepted.
func (r *Router) monetizationPriceErr(stars int64) error {
	if stars > 0 && r.monetizationOff() {
		return monetizationDisabledErr()
	}
	return nil
}

// monetizationOffGiftCatalogHash is the hash of the empty gift catalog
// payments.getStarGifts answers while monetization is off.
const monetizationOffGiftCatalogHash = 0x4d4f4e30

// monetizationGlobalPrivacy hides the paid-message price and the gift
// button from the account's own privacy settings while monetization is off.
// The stored values are kept (onAccountSetGlobalPrivacySettings preserves
// them) and come back when the switch is turned on again.
func (r *Router) monetizationGlobalPrivacy(gp domain.GlobalPrivacy) domain.GlobalPrivacy {
	if r.monetizationOff() {
		gp.NoncontactPeersPaidStars = 0
		gp.DisplayGiftsButton = false
	}
	return gp
}

// applyMonetizationToChannelFull leaves out the channel capabilities the
// clients gate on without an app config key while monetization is off:
// paid media, paid reactions, the channel Stars wallet and revenue, gifts to
// the channel and a paid-messages price. A broadcast channel keeps
// paid_messages_available when it has Direct Messages, which share the flag.
func (r *Router) applyMonetizationToChannelFull(full *tg.ChannelFull, ch domain.Channel) {
	if full == nil || !r.monetizationOff() {
		return
	}
	full.SetPaidMediaAllowed(false)
	full.SetPaidReactionsAvailable(false)
	full.SetCanViewStarsRevenue(false)
	full.SetCanViewRevenue(false)
	full.SetStargiftsAvailable(false)
	full.Flags2.Unset(21)
	full.SendPaidMessagesStars = 0
	if !(ch.Broadcast && ch.BroadcastMessagesAllowed) {
		full.SetPaidMessagesAvailable(false)
	}
}
