package domain

import "errors"

// Localized bot profile texts and default administrator rights (Bot API
// setMyName / setMyDescription / setMyShortDescription with language_code,
// setMyDefaultAdministratorRights; MTProto bots.setBotInfo with lang_code and
// bots.setBot{Group,Broadcast}DefaultAdminRights).
//
// The default texts (no language) stay where they always were: the name in
// users.first_name, the short description ("about") in users.about and the
// description ("What can this bot do?") in bots.description. A language only
// stores what was set for it; every unset field falls back to the default,
// as Telegram shows the default to users whose language has no dedicated
// value.

// MaxBotLocalizedLanguages bounds how many languages one bot may localize.
// Telegram has no documented limit; this only keeps a bot from filling the
// table with garbage.
const MaxBotLocalizedLanguages = 200

// ErrBotLocalizedLimit is returned when a bot localizes too many languages.
var ErrBotLocalizedLimit = errors.New("bot localized info limit reached")

// BotLocalizedInfo is what one language overrides. Has* report a stored value;
// an override is never empty (setting "" removes it).
type BotLocalizedInfo struct {
	LangCode       string
	Name           string
	HasName        bool
	About          string
	HasAbout       bool
	Description    string
	HasDescription bool
}

// IsZero reports whether the language overrides nothing.
func (i BotLocalizedInfo) IsZero() bool {
	return !i.HasName && !i.HasAbout && !i.HasDescription
}

// Apply returns i changed by upd: a set field with an empty value removes the
// override, a set field with text stores it.
func (i BotLocalizedInfo) Apply(upd BotInfoUpdate) BotLocalizedInfo {
	if upd.SetName {
		i.Name, i.HasName = upd.Name, upd.Name != ""
	}
	if upd.SetAbout {
		i.About, i.HasAbout = upd.About, upd.About != ""
	}
	if upd.SetDescription {
		i.Description, i.HasDescription = upd.Description, upd.Description != ""
	}
	if !i.HasName {
		i.Name = ""
	}
	if !i.HasAbout {
		i.About = ""
	}
	if !i.HasDescription {
		i.Description = ""
	}
	return i
}

// BotDisplayInfo is the name, about and description one language resolves to.
type BotDisplayInfo struct {
	Name        string
	About       string
	Description string
}

// WithLocalized overlays the overrides of one language on the defaults.
func (d BotDisplayInfo) WithLocalized(info BotLocalizedInfo) BotDisplayInfo {
	if info.HasName {
		d.Name = info.Name
	}
	if info.HasAbout {
		d.About = info.About
	}
	if info.HasDescription {
		d.Description = info.Description
	}
	return d
}

// BotStarsLedgerEntry is one entry of a bot's Stars wallet as the Bot API
// getStarTransactions reports it. ChargeID is the telegram_payment_charge_id
// of the invoice the entry belongs to (empty for entries without one) and
// Payload that invoice's payload.
type BotStarsLedgerEntry struct {
	ID         int64
	PeerUserID int64
	Amount     int64
	Date       int
	Reason     StarsTransactionReason
	ChargeID   string
	Payload    string
	// PaidMedia is the media a paid_media entry sold. // wave3-paidmedia
	PaidMedia *MessagePaidMedia
	// StarRef is the affiliate side of the entry's payment. // wave3-affiliate
	StarRef *BotStarsLedgerStarRef
}
