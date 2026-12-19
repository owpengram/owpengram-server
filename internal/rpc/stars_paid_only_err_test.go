package rpc

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/tgerr"

	"telesrv/internal/domain"
)

// A purchased-only refusal whose whole balance covers the price must not
// read as BALANCE_TOO_LOW: Android retries that error in a loop when its own
// balance check passes.
func TestStarsErrSeparatesPaidOnlyFromLowBalance(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"balance covers price", &domain.StarsPaidOnlyError{Price: 50, Purchased: 10, Balance: 80}, "STARS_PAID_ONLY"},
		{"balance equals price", &domain.StarsPaidOnlyError{Price: 50, Purchased: 0, Balance: 50}, "STARS_PAID_ONLY"},
		{"wrapped, covered", fmt.Errorf("pay: %w", &domain.StarsPaidOnlyError{Price: 5, Balance: 9}), "STARS_PAID_ONLY"},
		{"balance short", &domain.StarsPaidOnlyError{Price: 50, Purchased: 10, Balance: 20}, "BALANCE_TOO_LOW"},
		{"bare paid-only", domain.ErrStarsPaidOnly, "BALANCE_TOO_LOW"},
		{"insufficient", domain.ErrStarsInsufficient, "BALANCE_TOO_LOW"},
	}
	for _, tc := range cases {
		var rpcErr *tgerr.Error
		if got := starsErr(tc.err); !errors.As(got, &rpcErr) || rpcErr.Type != tc.want {
			t.Errorf("%s: starsErr = %v, want %s", tc.name, got, tc.want)
		}
	}
}

func TestStarsPaidOnlyPopupIsRateLimited(t *testing.T) {
	const uid = int64(-987654321) // never a real user
	t0 := time.Unix(1_800_000_000, 0)
	if !starsPaidOnlyPopupDue(uid, t0) {
		t.Fatal("first popup must be due")
	}
	if starsPaidOnlyPopupDue(uid, t0.Add(5*time.Second)) {
		t.Fatal("a popup 5 s later must be skipped")
	}
	if !starsPaidOnlyPopupDue(uid, t0.Add(31*time.Second)) {
		t.Fatal("a popup after the gap must be due")
	}
}
