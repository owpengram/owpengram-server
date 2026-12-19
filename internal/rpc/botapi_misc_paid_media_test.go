package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	"github.com/owpengram/owpengram-td/clock"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// wave4-misc: the selling bot's MTProto sessions get
// updateBotPurchasedPaidMedia with the buyer and the payload; media without a
// payload or sold by a channel sends nothing.
func TestPaidMediaPurchasePushesUpdateBotPurchasedPaidMedia(t *testing.T) {
	sessions := &captureSessions{}
	r := New(Config{}, Deps{Sessions: sessions, BotAPIUpdates: memory.NewBotAPIUpdateStore()}, zaptest.NewLogger(t), clock.System)
	ctx := context.Background()
	const botID, buyerID = 7001, 7002
	charge := domain.StarsCharge{ChargeID: "c-1", PaidAt: 100}

	r.notifyPaidMediaPurchase(ctx, buyerID, charge, &domain.MessagePaidMedia{PayeeType: domain.PeerTypeUser, PayeeID: botID})
	r.notifyPaidMediaPurchase(ctx, buyerID, charge, &domain.MessagePaidMedia{PayeeType: domain.PeerTypeChannel, PayeeID: botID, Payload: "x"})
	if pushed := sessions.pushedUserIDs(); len(pushed) != 0 {
		t.Fatalf("pushed without payload / for a channel: %v", pushed)
	}

	r.notifyPaidMediaPurchase(ctx, buyerID, charge, &domain.MessagePaidMedia{PayeeType: domain.PeerTypeUser, PayeeID: botID, Payload: "order-7"})
	pushed := sessions.pushedUserIDs()
	if len(pushed) != 1 || pushed[0] != botID {
		t.Fatalf("pushed to %v, want the bot", pushed)
	}
	updates, ok := sessions.lastUserPush().(*tg.Updates)
	if !ok || len(updates.Updates) != 1 {
		t.Fatalf("push = %#v", sessions.lastUserPush())
	}
	got, ok := updates.Updates[0].(*tg.UpdateBotPurchasedPaidMedia)
	if !ok || got.UserID != buyerID || got.Payload != "order-7" {
		t.Fatalf("update = %#v", updates.Updates[0])
	}
}
