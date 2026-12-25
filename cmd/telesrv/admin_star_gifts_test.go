package main

import (
	"context"
	"testing"
	"time"

	"github.com/owpengram/owpengram-td/clock"
	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

// adminGrantGifts is the slice of the gift service the admin "Give gift"
// path touches. Like the postgres store, its GrantUnique refuses an undated
// collectible (issue #15: "stargift: invalid collectible definition").
type adminGrantGifts struct {
	rpc.GiftsService
	grants []domain.AdminStarGiftGrant
}

func (g *adminGrantGifts) GiftByID(_ context.Context, id int64) (domain.StarGift, bool, error) {
	return domain.StarGift{ID: id, Title: "Owl", Stars: 50}, true, nil
}

func (g *adminGrantGifts) CollectiblePreview(_ context.Context, giftID int64) (domain.StarGiftUpgradePreview, bool, error) {
	return domain.StarGiftUpgradePreview{GiftID: giftID, SupplyTotal: 10}, true, nil
}

func (g *adminGrantGifts) GrantUnique(_ context.Context, req domain.AdminStarGiftGrant) (domain.AdminStarGiftGrantResult, error) {
	if req.Date <= 0 {
		return domain.AdminStarGiftGrantResult{}, domain.ErrStarGiftCollectibleInvalid
	}
	g.grants = append(g.grants, req)
	return domain.AdminStarGiftGrantResult{}, nil
}

// The admin console's GrantUnique goes through the router, which stamps the
// sender and the delivery date before the store sees the grant -- even when
// the caller left the date out.
func TestAdminStarGiftCatalogGrantUniqueStampsDate(t *testing.T) {
	gifts := &adminGrantGifts{}
	router := rpc.New(rpc.Config{}, rpc.Deps{Gifts: gifts}, zap.NewNop(), clock.System)
	catalog := adminStarGiftCatalog{router: router}
	before := time.Now().Unix()
	_, err := catalog.GrantUnique(context.Background(), domain.AdminStarGiftGrant{
		Recipient:  domain.Peer{Type: domain.PeerTypeUser, ID: 42},
		GiftID:     7,
		Upgrade:    true,
		CommandKey: "admin-gift:test",
	})
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if len(gifts.grants) != 1 {
		t.Fatalf("grants = %d, want 1", len(gifts.grants))
	}
	grant := gifts.grants[0]
	if int64(grant.Date) < before || int64(grant.Date) > time.Now().Unix() {
		t.Fatalf("grant date = %d, want the time of the call", grant.Date)
	}
	if grant.SenderID != domain.OfficialSystemUserID {
		t.Fatalf("sender = %d, want the official system account", grant.SenderID)
	}
}
