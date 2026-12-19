package botapi

import (
	"testing"

	"telesrv/internal/domain"
)

// wave3-affiliate
func TestStarTransactionAffiliateProjections(t *testing.T) {
	payer := domain.User{ID: 10, FirstName: "Payer"}
	aff := domain.User{ID: 11, FirstName: "Affiliate"}
	sponsor := domain.User{ID: 12, FirstName: "Sponsor", Bot: true}
	users := map[int64]domain.User{10: payer, 11: aff, 12: sponsor}

	paid := apiStarTransaction(domain.BotStarsLedgerEntry{ID: 1, ChargeID: "c1", Amount: 40, Reason: domain.StarsReasonBotInvoice,
		PeerUserID: payer.ID, StarRef: &domain.BotStarsLedgerStarRef{Affiliate: domain.Peer{Type: domain.PeerTypeUser, ID: aff.ID},
			CommissionPermille: 200, CommissionAmount: 10}}, users)
	source := paid["source"].(map[string]any)
	info, ok := source["affiliate"].(map[string]any)
	if !ok || info["commission_per_mille"] != 200 || info["amount"] != int64(10) || info["affiliate_user"] == nil {
		t.Fatalf("affiliate info = %#v", source)
	}

	refund := apiStarTransaction(domain.BotStarsLedgerEntry{ID: 2, ChargeID: "c1-refund", Amount: -40, Reason: domain.StarsReasonBotRefund,
		PeerUserID: payer.ID, StarRef: &domain.BotStarsLedgerStarRef{Affiliate: domain.Peer{Type: domain.PeerTypeChannel, ID: 77},
			AffiliateChannel: &domain.Channel{ID: 77, Title: "Promo", Broadcast: true}, CommissionPermille: 200, CommissionAmount: -10}}, users)
	receiver := refund["receiver"].(map[string]any)
	info, ok = receiver["affiliate"].(map[string]any)
	if !ok || info["amount"] != int64(-10) || info["affiliate_chat"] == nil || info["affiliate_user"] != nil {
		t.Fatalf("refund affiliate info = %#v", receiver)
	}

	earned := apiStarTransaction(domain.BotStarsLedgerEntry{ID: 3, ChargeID: "c9-aff", Amount: 5, Reason: domain.StarsReasonStarRefCommission,
		PeerUserID: sponsor.ID, StarRef: &domain.BotStarsLedgerStarRef{Sponsor: sponsor.ID, CommissionPermille: 50}}, users)
	partner := earned["source"].(map[string]any)
	if partner["type"] != "affiliate_program" || partner["commission_per_mille"] != 50 || partner["sponsor_user"] == nil || partner["affiliate"] != nil {
		t.Fatalf("affiliate program partner = %#v", partner)
	}

	plain := apiStarTransaction(domain.BotStarsLedgerEntry{ID: 4, ChargeID: "c2", Amount: 40, Reason: domain.StarsReasonBotInvoice, PeerUserID: payer.ID}, users)
	if _, ok := plain["source"].(map[string]any)["affiliate"]; ok {
		t.Fatal("affiliate info on an unreferred payment")
	}
}
