package domain

import (
	"errors"
	"time"
)

// wave3-affiliate: bot affiliate programs (Telegram "Star referral programs",
// core.telegram.org/api/bots/referrals).
//
// A bot owner opens a program (bots.updateStarRefProgram): a commission in
// per mille and a duration in months (or forever). An affiliate (the user, a
// bot the user owns, or a channel the user manages) joins it
// (payments.connectStarRefBot) and gets a referral link
// t.me/<bot>?start=_tgr_<code>. A user who starts the bot for the first time
// through that link is bound to the affiliate; for duration_months after that,
// every payment of the user to the bot (invoice, invoice link, subscription
// renewal, paid media) splits: the commission goes to the affiliate as pending
// earnings, the rest to the bot.

// Limits, as Telegram's app config advertises them
// (starref_min_commission_permille / starref_max_commission_permille; tdesktop
// and tdlib fall back to the same 1 and 900).
const (
	StarRefMinCommissionPermille = 1
	StarRefMaxCommissionPermille = 900
	StarRefMaxDurationMonths     = 36
	// StarRefEndDelay: an ended program keeps running for this long
	// (userFull.starref_program.end_date, "about 24 hours after the call").
	StarRefEndDelay = 24 * 60 * 60
	// StarRefStartPrefix is the start parameter prefix of referral links
	// (app config starref_start_param_prefixes).
	StarRefStartPrefix = "_tgr_"
	// StarRefCodeMaxLen bounds a referral code (the start parameter allows 64
	// characters including the prefix).
	StarRefCodeMaxLen = 32
	// StarRefListLimit caps one page of connections or suggested programs.
	StarRefListLimit = 100
)

// StarsReasonStarRefCommission is an affiliate's commission on a referred
// user's payment to a bot (positive), or its reversal on refund (negative).
// It lands in a bot or channel wallet, or in a user's personal balance once
// its hold ends.
const StarsReasonStarRefCommission StarsTransactionReason = "starref_commission"

var (
	ErrStarRefProgramInvalid   = errors.New("star ref program invalid")
	ErrStarRefPermilleInvalid  = errors.New("star ref commission invalid")
	ErrStarRefDurationInvalid  = errors.New("star ref duration invalid")
	ErrStarRefPermilleTooLow   = errors.New("star ref commission can only be raised")
	ErrStarRefDurationTooShort = errors.New("star ref duration can only be raised")
	ErrStarRefAwaitingEnd      = errors.New("star ref program is ending")
	ErrStarRefNoProgram        = errors.New("bot has no open affiliate program")
	ErrStarRefExpired          = errors.New("star ref link expired")
	ErrStarRefNotFound         = errors.New("star ref connection not found")
	ErrStarRefAffiliateInvalid = errors.New("star ref affiliate invalid")
	ErrStarRefCodeTaken        = errors.New("star ref code taken")
	ErrStarRefHashRevoked      = errors.New("star ref link already revoked")
)

// StarRefProgram is one affiliate program of a bot. EndDate is 0 while it
// runs; once ended it stays visible until EndDate passes.
type StarRefProgram struct {
	ID                 int64
	BotUserID          int64
	CommissionPermille int
	DurationMonths     int // 0 = forever
	StartDate          int
	EndDate            int
}

// Open reports whether the program accepts new affiliates and referrals.
func (p StarRefProgram) Open() bool { return p.ID > 0 && p.EndDate == 0 }

// Visible reports whether the program is still shown in userFull
// (running, or ending but not yet ended).
func (p StarRefProgram) Visible(now int) bool {
	return p.ID > 0 && (p.EndDate == 0 || p.EndDate > now)
}

// ValidateStarRefProgramChange checks an update of a running program (or the
// creation of a new one when current is not open): commission in the limits,
// duration 0..36 months, and on a running program neither may go down
// (Telegram: "can only be raised; lowering requires terminating"). A forever
// program (0) is the longest duration.
func ValidateStarRefProgramChange(current StarRefProgram, permille, months int) error {
	if permille < StarRefMinCommissionPermille || permille > StarRefMaxCommissionPermille {
		return ErrStarRefPermilleInvalid
	}
	if months < 0 || months > StarRefMaxDurationMonths {
		return ErrStarRefDurationInvalid
	}
	if !current.Open() {
		return nil
	}
	if permille < current.CommissionPermille {
		return ErrStarRefPermilleTooLow
	}
	if starRefDurationRank(months) < starRefDurationRank(current.DurationMonths) {
		return ErrStarRefDurationTooShort
	}
	return nil
}

func starRefDurationRank(months int) int {
	if months == 0 {
		return StarRefMaxDurationMonths + 1
	}
	return months
}

// StarRefCommission is the affiliate's share of amount: floor(amount *
// permille / 1000), in whole Stars. The bot keeps the rest, so the two always
// add up to amount exactly. Telegram pays the fraction in nanostars; this
// server has whole Stars only and the fraction stays with the bot.
func StarRefCommission(amount int64, permille int) int64 {
	if amount <= 0 || permille <= 0 || permille >= 1000 {
		return 0
	}
	return amount * int64(permille) / 1000
}

// StarRefReferralActive reports whether a referral bound at boundAt still
// earns at date under a program of durationMonths (0 = forever). Months are
// calendar months in UTC.
func StarRefReferralActive(boundAt, durationMonths, date int) bool {
	if boundAt <= 0 || date < boundAt {
		return false
	}
	if durationMonths <= 0 {
		return true
	}
	until := time.Unix(int64(boundAt), 0).UTC().AddDate(0, durationMonths, 0).Unix()
	return int64(date) < until
}

// StarRefAffiliateKind says which wallet an affiliate's commission goes to.
type StarRefAffiliateKind string

const (
	StarRefAffiliateUser    StarRefAffiliateKind = "user"    // the user's own balance (after the hold)
	StarRefAffiliateBot     StarRefAffiliateKind = "bot"     // a bot wallet
	StarRefAffiliateChannel StarRefAffiliateKind = "channel" // a channel wallet
)

// StarRefAffiliate is the peer a commission is paid to.
type StarRefAffiliate struct {
	Kind StarRefAffiliateKind
	ID   int64
}

// Valid reports whether the affiliate names a real peer kind.
func (a StarRefAffiliate) Valid() bool {
	switch a.Kind {
	case StarRefAffiliateUser, StarRefAffiliateBot, StarRefAffiliateChannel:
		return a.ID > 0
	}
	return false
}

// Peer is the MTProto peer of the affiliate (bots are users).
func (a StarRefAffiliate) Peer() Peer {
	if a.Kind == StarRefAffiliateChannel {
		return Peer{Type: PeerTypeChannel, ID: a.ID}
	}
	return Peer{Type: PeerTypeUser, ID: a.ID}
}

// StarRefConnection is one affiliate joined to one program.
type StarRefConnection struct {
	ID        int64
	Code      string
	BotUserID int64
	Affiliate StarRefAffiliate
	Date      int
	Revoked   bool
	RevokedAt int
	// Program is the program the connection was made under.
	Program StarRefProgram
	// Participants: users bound through this connection. Revenue: Stars the
	// affiliate earned through it, net of refunds.
	Participants int64
	Revenue      int64
}

// LinkValid reports whether the referral link still binds new users: not
// revoked and its program still open.
func (c StarRefConnection) LinkValid() bool {
	return c.ID > 0 && !c.Revoked && c.Program.Open()
}

// ShownRevoked is the connectedBotStarRef.revoked flag: revoked by the
// affiliate, or its program ended ("all affiliate links are invalidated").
func (c StarRefConnection) ShownRevoked(now int) bool {
	return c.Revoked || !c.Program.Visible(now)
}

// StarRefCodeFromStartParam extracts the referral code from a start
// parameter carrying the _tgr_ prefix.
func StarRefCodeFromStartParam(param string) (string, bool) {
	if len(param) <= len(StarRefStartPrefix) || param[:len(StarRefStartPrefix)] != StarRefStartPrefix {
		return "", false
	}
	code := param[len(StarRefStartPrefix):]
	return code, ValidStarRefCode(code)
}

// ValidStarRefCode reports whether code looks like one of ours: 1..32
// characters of [A-Za-z0-9_-].
func ValidStarRefCode(code string) bool {
	if code == "" || len(code) > StarRefCodeMaxLen {
		return false
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// StarRefSuggestOrder orders payments.getSuggestedStarRefBots.
type StarRefSuggestOrder int

const (
	StarRefSuggestByCommission StarRefSuggestOrder = iota // default: highest commission first
	StarRefSuggestByRevenue                               // order_by_revenue
	StarRefSuggestByDate                                  // order_by_date: newest program first
)

// StarRefLedgerInfo is the affiliate side of one split payment, used to
// decorate Stars transactions: the bot's row shows the affiliate and its
// share, the affiliate's row the commission rate.
type StarRefLedgerInfo struct {
	ChargeKey          string
	BotUserID          int64
	PayerUserID        int64
	Affiliate          StarRefAffiliate
	CommissionPermille int
	GrossAmount        int64
	CommissionAmount   int64
	ReversedAmount     int64
	Refunded           bool
	HoldUntil          int
	Released           bool
}

// StarRef ledger key suffixes: the affiliate's credit is keyed
// "<charge>-aff", its reversal "<charge>-aff-refund".
const (
	StarRefCreditKeySuffix = "-aff"
	StarRefRefundKeySuffix = "-aff-refund"
)

// StarRefChargeKeyOf maps a ledger key of either side of a split payment
// back to the payment's charge key, with the side it belongs to.
func StarRefChargeKeyOf(key string) (chargeKey string, affiliateSide bool) {
	switch {
	case len(key) > len(StarRefRefundKeySuffix) && key[len(key)-len(StarRefRefundKeySuffix):] == StarRefRefundKeySuffix:
		return key[:len(key)-len(StarRefRefundKeySuffix)], true
	case len(key) > len(StarRefCreditKeySuffix) && key[len(key)-len(StarRefCreditKeySuffix):] == StarRefCreditKeySuffix:
		return key[:len(key)-len(StarRefCreditKeySuffix)], true
	case len(key) > len("-refund") && key[len(key)-len("-refund"):] == "-refund":
		return key[:len(key)-len("-refund")], false
	}
	return key, false
}

// BotStarsLedgerStarRef is the affiliate side of a Bot API
// getStarTransactions entry. On the paid bot's own entry Affiliate is the
// peer that got CommissionAmount (AffiliateInfo); on an affiliate bot's
// commission entry Sponsor is the bot that paid it
// (TransactionPartnerAffiliateProgram).
type BotStarsLedgerStarRef struct {
	Affiliate          Peer
	AffiliateChannel   *Channel
	Sponsor            int64
	CommissionPermille int
	CommissionAmount   int64
}
