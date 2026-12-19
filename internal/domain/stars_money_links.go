package domain

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Bot API wave 3 "money": invoice links (createInvoiceLink), payment forms
// and charges.
//
// A link is a reusable XTR invoice a bot hands out as https://<host>/$<slug>.
// Every payments.getPaymentForm on it issues a fresh one-shot form; paying the
// form creates exactly one charge. The charge id is derived from the form id,
// so a resubmitted or raced sendStarsForm replays the same charge instead of
// debiting twice. Subscription renewals create charges without a form, keyed
// by subscription and period.

const (
	// StarsSubscriptionPeriod is the only period Telegram accepts for Stars
	// subscriptions (30 days), for bots and channels alike.
	StarsSubscriptionPeriod = 2592000
	// StarsSubscriptionMaxAmount is Telegram's price cap per period.
	StarsSubscriptionMaxAmount = 10000
	// BotInvoiceLinkMaxPayload is the Bot API payload budget (1-128 bytes).
	BotInvoiceLinkMaxPayload = 128
	// BotInvoiceLinkMaxAmount caps a one-off link price: a server-side guard
	// against typos, well above any real Stars invoice.
	BotInvoiceLinkMaxAmount = 100000
	// StarsPaymentFormTTL is how long an issued form can still be paid.
	StarsPaymentFormTTL = 3600
)

// Payment form kinds.
const (
	StarsFormInvoiceLink = "invoice_link"
	StarsFormChatInvite  = "chat_invite"
)

var (
	ErrStarsInvoiceLinkNotFound = errors.New("stars invoice link not found")
	ErrStarsPaymentFormInvalid  = errors.New("stars payment form invalid")
	ErrStarsPaymentFormExpired  = errors.New("stars payment form expired")
	ErrStarsChargeRefunded      = errors.New("stars charge already refunded")
)

// BotInvoiceLink is a stored createInvoiceLink result.
type BotInvoiceLink struct {
	ID                 int64
	BotUserID          int64
	Slug               string
	Title              string
	Description        string
	Payload            string
	Amount             int64
	PhotoURL           string
	PhotoSize          int
	PhotoWidth         int
	PhotoHeight        int
	SubscriptionPeriod int
	Date               int
}

// Valid checks the Bot API limits for an XTR invoice link.
func (l BotInvoiceLink) Valid() bool {
	title := strings.TrimSpace(l.Title)
	if l.BotUserID <= 0 || l.Date <= 0 || title == "" ||
		utf8.RuneCountInString(l.Title) > BotInvoiceMaxTitle ||
		utf8.RuneCountInString(l.Description) > BotInvoiceMaxDescription ||
		len(l.Payload) > BotInvoiceLinkMaxPayload || l.Amount <= 0 {
		return false
	}
	switch l.SubscriptionPeriod {
	case 0:
		return l.Amount <= BotInvoiceLinkMaxAmount
	case StarsSubscriptionPeriod:
		return l.Amount <= StarsSubscriptionMaxAmount
	default:
		return false
	}
}

// IsSubscription reports whether paying the link starts a subscription.
func (l BotInvoiceLink) IsSubscription() bool { return l.SubscriptionPeriod > 0 }

// StarsPaymentForm is one issued payments.getPaymentForm answer. ChargeID is
// set once the form has been paid.
type StarsPaymentForm struct {
	FormID     int64
	UserID     int64
	Kind       string
	LinkID     int64
	ChannelID  int64
	InviteHash string
	Amount     int64
	Period     int
	Date       int
	ChargeID   string
}

// StarsChargeIDForForm is the charge id a paid form gets. It never collides
// with bot_invoices charge ids ("botinv-<id>").
func StarsChargeIDForForm(formID int64) string {
	return "stf-" + uitoa(uint64(formID))
}

// StarsCharge is one settled user payment to a bot or a channel outside the
// message-invoice table: an invoice link payment or a subscription period.
type StarsCharge struct {
	ID                int64
	ChargeID          string
	PayerUserID       int64
	Payee             Peer // a bot user or a channel
	Amount            int64
	Reason            StarsTransactionReason // user-side reason
	FormID            int64
	LinkID            int64
	SubscriptionID    int64
	Title             string
	Description       string
	Payload           string
	InvoiceSlug       string
	SubscriptionUntil int
	RecurringInit     bool
	RecurringUsed     bool
	PaidAt            int
	Refunded          bool
	RefundedAt        int
}

func uitoa(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// ErrStarsSubscriptionActive means the user already has a live subscription
// on the same link or invite.
var ErrStarsSubscriptionActive = errors.New("stars subscription already active")
