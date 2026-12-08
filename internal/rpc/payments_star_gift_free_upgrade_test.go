package rpc

import (
	"testing"

	"github.com/owpengram/owpengram-td/tg"

	"telesrv/internal/domain"
)

// Auction gifts can carry a collectible pool with no upgrade fee. The price 0
// must still be advertised while the pool has supply, and never without one.
func TestStarGiftFreeUpgradeProjectionRequiresAvailablePool(t *testing.T) {
	for _, available := range []bool{false, true} {
		gift := domain.StarGift{ID: 1, UpgradeStars: 0}
		if available {
			gift.UpgradeTotal = 2
		}
		projected := tgStarGift(gift)
		price, set := projected.GetUpgradeStars()
		if set != available || price != 0 {
			t.Fatalf("available=%v price=%d set=%v", available, price, set)
		}
	}
	action := tgMessageActionStarGift(&domain.MessageStarGiftAction{GiftID: 1, CanUpgrade: true}).(*tg.MessageActionStarGift)
	price, set := action.Gift.(*tg.StarGift).GetUpgradeStars()
	if !set || price != 0 || !action.CanUpgrade {
		t.Fatal("free upgrade missing from service message")
	}
}
