package domain

import "testing"

func TestStarsPaidAvailable(t *testing.T) {
	bot := Peer{Type: PeerTypeUser, ID: PremiumBotUserID}
	other := Peer{Type: PeerTypeUser, ID: 42}
	txns := []StarsTransaction{
		{Reason: StarsReasonGrant, Amount: 1000},
		{Reason: StarsReasonMonthlyClaim, Amount: 1000},
		{Reason: StarsReasonGiftOffer, Amount: 3000},
		{Reason: StarsReasonCryptoPurchase, Amount: 2500},
		{Reason: StarsReasonDonationDeposit, Amount: 100},
		{Reason: StarsReasonBotInvoice, Amount: -1000, Peer: bot},  // username
		{Reason: StarsReasonBotRefund, Amount: 1000, Peer: bot},    // refunded
		{Reason: StarsReasonBotInvoice, Amount: -300, Peer: bot},   // username
		{Reason: StarsReasonBotInvoice, Amount: -500, Peer: other}, // another bot: not counted
		{Reason: StarsReasonPremium, Amount: -265},
		{Reason: StarsReasonGift, Amount: -2000}, // gifts never count
	}
	if got, want := StarsPaidAvailable(txns, PremiumBotUserID), int64(2500+100-300-265); got != want {
		t.Fatalf("StarsPaidAvailable = %d, want %d", got, want)
	}
	if got := StarsPaidAvailable([]StarsTransaction{{Reason: StarsReasonPremium, Amount: -265}}, PremiumBotUserID); got != 0 {
		t.Fatalf("negative budget = %d, want 0", got)
	}
}
