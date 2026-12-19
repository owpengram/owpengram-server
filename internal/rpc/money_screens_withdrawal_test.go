package rpc

import (
	"testing"

	"telesrv/internal/compat/tdesktop"
	"telesrv/internal/domain"
)

// money-screens: there is no Stars withdrawal, so every starsRevenueStatus
// the server builds (the zero stub and the bot / channel wallets) must say
// withdrawal_enabled=false and carry no next_withdrawal_at.
func TestStarsRevenueStatusNeverEnablesWithdrawal(t *testing.T) {
	for _, ton := range []bool{false, true} {
		stats := tdesktop.StarsRevenueStats(ton)
		if stats.Status.WithdrawalEnabled {
			t.Fatalf("stub (ton=%v): withdrawal_enabled = true", ton)
		}
		if _, ok := stats.Status.GetNextWithdrawalAt(); ok {
			t.Fatalf("stub (ton=%v): next_withdrawal_at set", ton)
		}
	}
	stats := tdesktop.StarsRevenueStats(false)
	stats.Status.WithdrawalEnabled = true
	applyStarsWalletStatus(stats, domain.StarsWalletStatus{Balance: 50, Available: 30, OverallRevenue: 70})
	if stats.Status.WithdrawalEnabled {
		t.Fatalf("wallet status: withdrawal_enabled = true")
	}
	if _, ok := stats.Status.GetNextWithdrawalAt(); ok {
		t.Fatalf("wallet status: next_withdrawal_at set")
	}
}
