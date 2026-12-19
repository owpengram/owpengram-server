package domain

import (
	"errors"
	"strconv"
)

// Bot API wave 3 "money", phase 2: Stars subscriptions.
//
// A subscription is bought with an invoice link that has a subscription
// period (a bot subscription) or with a paid channel invite link (a channel
// subscription). It is paid for one period at a time: the first period when
// the user pays the form, every later one by the renewal job when until_date
// is reached. A renewal debits the user's Stars (purchased Stars only when
// TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS is on); without enough Stars, or when
// the user or the bot cancelled it, the subscription ends and a channel
// subscriber is removed from the channel.

// StarsSubscription is one user's subscription to a bot or a channel.
type StarsSubscription struct {
	ID             int64
	UserID         int64
	Peer           Peer // the bot (user peer) or the channel
	LinkID         int64
	InviteHash     string
	Amount         int64
	Period         int
	Title          string
	Payload        string
	InvoiceSlug    string
	PhotoURL       string
	StartedAt      int
	UntilDate      int
	Canceled       bool // by the user: no renewal, access until UntilDate
	BotCanceled    bool // by the bot (editUserStarSubscription)
	MissingBalance bool // ended because a renewal could not be paid
	Ended          bool
	Periods        int // paid periods so far
	UpdatedAt      int
}

// PublicID is the subscription id the MTProto and Bot API layers show.
func (s StarsSubscription) PublicID() string { return "sub" + strconv.FormatInt(s.ID, 10) }

// ParseStarsSubscriptionID reverses PublicID.
func ParseStarsSubscriptionID(raw string) (int64, bool) {
	if len(raw) < 4 || raw[:3] != "sub" {
		return 0, false
	}
	id, err := strconv.ParseInt(raw[3:], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// Active reports whether the subscription still grants access at now.
func (s StarsSubscription) Active(now int) bool { return !s.Ended && s.UntilDate > now }

// Renews reports whether the renewal job will try to charge the next period.
func (s StarsSubscription) Renews() bool { return !s.Ended && !s.Canceled && !s.BotCanceled }

// StarsSubscriptionChargeID is the charge id of a subscription's n-th paid
// period (n >= 2; the first period is paid through a form).
func StarsSubscriptionChargeID(subID int64, period int) string {
	return "sub-" + strconv.FormatInt(subID, 10) + "-" + strconv.Itoa(period)
}

// ChannelInvitePricing is the Stars price of a channel subscription invite.
type ChannelInvitePricing struct {
	ChannelID int64
	Hash      string
	Period    int
	Amount    int64
	Expired   int // subscriptions bought through it that ended
}

// StarsRenewalOutcome is what one renewal attempt did.
type StarsRenewalOutcome string

const (
	StarsRenewalNotDue  StarsRenewalOutcome = "not_due"
	StarsRenewalRenewed StarsRenewalOutcome = "renewed"
	StarsRenewalEnded   StarsRenewalOutcome = "ended"
)

// StarsRenewalResult reports one renewal attempt.
type StarsRenewalResult struct {
	Outcome      StarsRenewalOutcome
	Subscription StarsSubscription
	Charge       StarsCharge
	// Message is the renewal's payment service message (bot subscriptions).
	Message SendPrivateTextResult
}

var (
	ErrStarsSubscriptionNotFound    = errors.New("stars subscription not found")
	ErrStarsSubscriptionBotCanceled = errors.New("stars subscription canceled by the bot")
)
