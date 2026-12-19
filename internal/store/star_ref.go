package store

import (
	"context"

	"telesrv/internal/domain"
)

// StarRefPrograms stores bot affiliate programs, affiliate connections,
// referred users and the commission ledger (wave3-affiliate). The money side
// (splitting a payment, reversing it on refund) runs inside the payment
// stores' own transactions; this interface covers everything else.
type StarRefPrograms interface {
	// StarRefProgram returns the bot's latest program (running, ending or
	// ended); found=false when the bot never had one.
	StarRefProgram(ctx context.Context, botID int64) (domain.StarRefProgram, bool, error)
	// StarRefPrograms returns the latest program of each of botIDs.
	StarRefPrograms(ctx context.Context, botIDs []int64) (map[int64]domain.StarRefProgram, error)
	// UpdateStarRefProgram creates, raises or ends (permille 0) the bot's
	// program at now, with Telegram's rules: domain.ErrStarRefAwaitingEnd
	// while an ended program has not reached its end date, raise-only
	// changes on a running one, ErrStarRefNoProgram when ending nothing.
	UpdateStarRefProgram(ctx context.Context, botID int64, permille, months, now int) (domain.StarRefProgram, error)
	// SuggestedStarRefPrograms lists open programs the affiliate has no live
	// connection to (and not the affiliate's own), with the total count.
	SuggestedStarRefPrograms(ctx context.Context, affiliate domain.StarRefAffiliate, order domain.StarRefSuggestOrder, offset, limit int) ([]domain.StarRefProgram, int, error)
	// ConnectStarRefBot joins the affiliate to the bot's open program,
	// returning its live connection (an existing one is returned as is).
	// code is used only when a new connection is made.
	ConnectStarRefBot(ctx context.Context, affiliate domain.StarRefAffiliate, botID int64, code string, now int) (domain.StarRefConnection, error)
	// StarRefConnections lists the affiliate's non-revoked connections,
	// newest first, after (offsetDate, offsetCode), with the total count.
	StarRefConnections(ctx context.Context, affiliate domain.StarRefAffiliate, offsetDate int, offsetCode string, limit int) ([]domain.StarRefConnection, int, error)
	// StarRefConnectionForBot returns the affiliate's non-revoked connection
	// to the bot.
	StarRefConnectionForBot(ctx context.Context, affiliate domain.StarRefAffiliate, botID int64) (domain.StarRefConnection, bool, error)
	// RevokeStarRefConnection revokes the affiliate's connection with code.
	// Users it already referred keep earning for their term.
	RevokeStarRefConnection(ctx context.Context, affiliate domain.StarRefAffiliate, code string, now int) (domain.StarRefConnection, error)
	// BindStarRefReferral binds userID to the connection with code when the
	// link is valid for botID: domain.ErrStarRefExpired otherwise. The user
	// is bound only on a first start of the bot (no earlier chat with it) and
	// only once (first referral wins); bound reports whether this call bound.
	BindStarRefReferral(ctx context.Context, botID int64, code string, userID int64, now int) (bound bool, err error)
	// StarRefLedgerInfo returns the split payments behind chargeKeys.
	StarRefLedgerInfo(ctx context.Context, chargeKeys []string) (map[string]domain.StarRefLedgerInfo, error)
	// ReleaseStarRefEarnings moves user affiliates' commissions whose hold
	// ended into their balances; it returns how many it moved.
	ReleaseStarRefEarnings(ctx context.Context, now, limit int) (int, error)
	// StarRefPendingEarnings sums a user affiliate's commissions still on hold.
	StarRefPendingEarnings(ctx context.Context, userID int64) (int64, error)
}
