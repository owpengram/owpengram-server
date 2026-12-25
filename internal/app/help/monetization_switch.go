package help

import (
	"bytes"
	"encoding/json"

	"telesrv/internal/domain"
)

// TELESRV_MONETIZATION_ENABLED=false makes the server messaging-only. The
// app config then carries every flag the official clients and our forks
// read to hide the paid features: Stars purchase and the Stars screens,
// gifts and the gift market, Premium purchase and gifting, giveaways,
// paid messages, revenue withdrawal, affiliate programs, the wallet and
// priced suggested posts. Where a client has no flag, the server side
// (rpc/monetization_switch.go) clears the per-peer capability flags and
// refuses the calls.
//
// Deliberately NOT sent: the *_amount_max limits of paid reactions, paid
// messages, paid media, subscriptions and group call messages. A 0 there
// crashes tdesktop's paid-message slider (Expects(valuesCount > 1)) and
// leaves broken one-step sliders on iOS and Web K; those screens are hidden
// by the per-peer flags instead. The suggested-post maxima are 0, which every
// client that reads them turns into "free suggestions only".
var monetizationOffAppConfig = []struct {
	key   string
	value string
}{
	{"premium_purchase_blocked", "true"},
	{"stars_purchase_blocked", "true"},
	{"stargifts_blocked", "true"},
	{"stars_gifts_enabled", "false"},
	{"giveaway_gifts_purchase_available", "false"},
	{"premium_gift_attach_menu_icon", "false"},
	{"premium_gift_text_field_icon", "false"},
	{"enable_gifts_in_profile", "false"},
	{"channel_revenue_withdrawal_enabled", "false"},
	{"stars_paid_messages_available", "false"},
	{"starref_program_allowed", "false"},
	{"starref_connect_allowed", "false"},
	{"wallet_available", "false"},
	{"stargifts_stars_resale", `"hidden"`},
	{"stargifts_ton_resale", `"hidden"`},
	{"stargifts_fragment_resale_enabled", "false"},
	{"stargifts_fixed_sale_enabled", "false"},
	{"stars_resale_ton_topup_enabled", "false"},
	{"onchain_stargift_offers_enabled", "false"},
	{"stars_spend_topup_invoice_disabled", "true"},
	{"stars_suggested_post_amount_max", "0"},
	{"ton_suggested_post_amount_max", "0"},
}

// WithMonetizationEnabled sets TELESRV_MONETIZATION_ENABLED (default true).
func WithMonetizationEnabled(enabled bool) Option {
	return func(s *Service) {
		s.monetizationDisabled = !enabled
	}
}

// withMonetizationDisabled overwrites the keys above on top of the code
// default or an operator's DB row and moves the hash, so clients with a
// cached app config refetch it and hide the screens (and show them again
// when the switch goes back on).
func withMonetizationDisabled(cfg domain.AppConfig, disabled bool) domain.AppConfig {
	if !disabled {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	for _, item := range monetizationOffAppConfig {
		values[item.key] = json.RawMessage(item.value)
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	return domain.AppConfig{Client: cfg.Client, Hash: cfg.Hash + 9000011, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}
