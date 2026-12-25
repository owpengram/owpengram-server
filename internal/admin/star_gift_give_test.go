package admin

import (
	"context"
	"testing"

	"telesrv/internal/domain"
)

// fakeGiveStarGifts records what GiveStarGift hands to GrantUnique and, like
// the postgres store (GrantUniqueStarGift), refuses an undated collectible.
type fakeGiveStarGifts struct {
	StarGiftCatalogService
	grants []domain.AdminStarGiftGrant
}

func (f *fakeGiveStarGifts) GiftByID(_ context.Context, id int64) (domain.StarGift, bool, error) {
	return domain.StarGift{ID: id, Title: "Owl", Stars: 50}, id == 7, nil
}

func (f *fakeGiveStarGifts) CollectiblePreview(_ context.Context, giftID int64) (domain.StarGiftUpgradePreview, bool, error) {
	return domain.StarGiftUpgradePreview{GiftID: giftID, UpgradeStars: 0, SupplyTotal: 100, Issued: 3}, true, nil
}

func (f *fakeGiveStarGifts) GrantUnique(_ context.Context, req domain.AdminStarGiftGrant) (domain.AdminStarGiftGrantResult, error) {
	if req.Upgrade && req.Date <= 0 {
		return domain.AdminStarGiftGrantResult{}, domain.ErrStarGiftCollectibleInvalid
	}
	f.grants = append(f.grants, req)
	return domain.AdminStarGiftGrantResult{}, nil
}

// Issue #15: "Give gift" with "Deliver as an upgraded collectible" failed
// with "stargift: invalid collectible definition" because the grant carried
// no date. Both the collectible and the plain grant are stamped with the
// command clock.
func TestGiveStarGiftStampsGrantDate(t *testing.T) {
	ctx := context.Background()
	gifts := &fakeGiveStarGifts{}
	svc := NewService(Dependencies{Commands: newMemoryCommandRepo(), StarGifts: gifts, Now: fixedNow})
	meta := func(id string) CommandMeta {
		return CommandMeta{CommandID: id, Actor: "ops", Reason: "giveaway"}
	}

	if _, err := svc.GiveStarGift(ctx, GiveStarGiftRequest{CommandMeta: meta("upgraded"), UserID: 42, GiftID: 7, Upgrade: true}); err != nil {
		t.Fatalf("give upgraded gift: %v", err)
	}
	if _, err := svc.GiveStarGift(ctx, GiveStarGiftRequest{CommandMeta: meta("plain"), ChannelID: 9, GiftID: 7}); err != nil {
		t.Fatalf("give plain gift: %v", err)
	}
	if len(gifts.grants) != 2 {
		t.Fatalf("grants = %d, want 2", len(gifts.grants))
	}
	want := int(fixedNow().Unix())
	for _, grant := range gifts.grants {
		if grant.Date != want {
			t.Fatalf("grant %q date = %d, want %d", grant.CommandKey, grant.Date, want)
		}
		if grant.SenderID != domain.OfficialSystemUserID {
			t.Fatalf("grant %q sender = %d", grant.CommandKey, grant.SenderID)
		}
	}
	if !gifts.grants[0].Upgrade || gifts.grants[0].Recipient != (domain.Peer{Type: domain.PeerTypeUser, ID: 42}) {
		t.Fatalf("upgraded grant = %+v", gifts.grants[0])
	}
}
