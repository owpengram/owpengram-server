package domain

import (
	"fmt"
	"strings"
)

// suggested-money: the Stars money rules of paid suggested posts, as Telegram
// applies them (core.telegram.org/api/suggested-posts and the app config
// defaults of the official clients: tdesktop main_app_config.cpp, Android
// AppGlobalConfig.java).
//
//  1. Suggesting a post with a price charges nothing.
//  2. Approval reserves the full price from the payer (always the
//     subscriber of the direct messages chat, never the channel). Without
//     enough Stars (or, with TELESRV_STARS_PAID_ONLY_BOT_PAYMENTS, without
//     enough purchased Stars) the approval fails with balance_too_low and
//     nothing moves; an admin may approve again later.
//  3. The post is published at its schedule date.
//  4. Once the post has stayed published for SuggestedPostAgeMin seconds,
//     counted from publication, the channel wallet is credited
//     price*SuggestedPostCommissionPermille/1000 (the earnings hold of the
//     wallet applies) and the rest is Telegram's commission, which leaves
//     circulation.
//  5. A post deleted before that age, or a suggestion deleted before it was
//     published, refunds the exact reserved price to the payer.
const (
	// SuggestedPostCommissionPermille is the channel's share of a Stars
	// price (app config stars_suggested_post_commission_permille).
	SuggestedPostCommissionPermille int64 = 850
	// SuggestedPostAgeMin is how long a paid post must stay published before
	// the channel is paid (app config stars_suggested_post_age_min).
	SuggestedPostAgeMin = 86400
	// SuggestedPostFutureMin / SuggestedPostFutureMax bound a schedule date
	// relative to now (app config stars_suggested_post_future_min/max).
	SuggestedPostFutureMin = SuggestedPostMinSendDelay
	SuggestedPostFutureMax = MaxSuggestedPostScheduleDelay
)

// SuggestedPostChannelShare is what the channel receives for a price.
func SuggestedPostChannelShare(price int64) int64 {
	if price <= 0 {
		return 0
	}
	return price * SuggestedPostCommissionPermille / 1000
}

// SuggestedPostLedgerKey is the idempotency key of one Stars movement of a
// suggested post: step is "escrow", "refund" or "payout". The pair
// (monoforum, suggestion message) is the approval's primary key, so every
// key is unique for the life of the server.
func SuggestedPostLedgerKey(monoforumID int64, messageID int, step string) string {
	return fmt.Sprintf("suggested_post:%d:%d:%s", monoforumID, messageID, step)
}

// IsSuggestedPostRefundLedgerKey reports whether a ledger key is the refund
// of a suggested post escrow.
func IsSuggestedPostRefundLedgerKey(key string) bool {
	return strings.HasPrefix(key, "suggested_post:") && strings.HasSuffix(key, ":refund")
}

// Ledger titles of the payer's rows.
const (
	SuggestedPostStarsTitle       = "Suggested post"
	SuggestedPostStarsRefundTitle = "Suggested post refund"
)
