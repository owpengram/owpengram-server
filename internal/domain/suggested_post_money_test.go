package domain

import "testing"

// suggested-money: the channel gets price*850/1000, rounded down, and the
// limits match Telegram's app config defaults.
func TestSuggestedPostChannelShare(t *testing.T) {
	cases := map[int64]int64{0: 0, -5: 0, 1: 0, 5: 4, 10: 8, 30: 25, 99: 84, 100: 85, 1000: 850, 100_000: 85_000}
	for price, want := range cases {
		if got := SuggestedPostChannelShare(price); got != want {
			t.Errorf("SuggestedPostChannelShare(%d) = %d, want %d", price, got, want)
		}
	}
	if SuggestedPostAgeMin != 86400 || SuggestedPostFutureMin != 300 || SuggestedPostFutureMax != 2678400 ||
		SuggestedPostMinStars != 5 || SuggestedPostMaxStars != 100_000 {
		t.Fatalf("suggested post limits drifted from Telegram's defaults")
	}
	if a, b := SuggestedPostLedgerKey(7, 3, "escrow"), SuggestedPostLedgerKey(7, 3, "refund"); a == b || a != "suggested_post:7:3:escrow" {
		t.Fatalf("ledger keys %q %q", a, b)
	}
	if !IsSuggestedPostRefundLedgerKey(SuggestedPostLedgerKey(7, 3, "refund")) || IsSuggestedPostRefundLedgerKey(SuggestedPostLedgerKey(7, 3, "payout")) {
		t.Fatalf("refund key detection")
	}
	if !IsStarsUserPaymentReason(StarsReasonSuggestedPost) {
		t.Fatalf("suggested post escrow must draw from the purchased-only budget")
	}
}
