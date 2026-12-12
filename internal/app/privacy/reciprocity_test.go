package privacy

import (
	"context"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestStatusHiddenByViewersMatrix(t *testing.T) {
	ctx := context.Background()
	const (
		hider   = int64(9101) // hides last seen from everyone, no Premium
		premium = int64(9102) // hides last seen from everyone, has Premium
		picky   = int64(9103) // hides last seen only from ownerB
		open    = int64(9104) // shows last seen to everyone
		ownerA  = int64(9201)
		ownerB  = int64(9202)
	)
	contacts := memory.NewContactStore()
	svc := NewService(memory.NewPrivacyStore(), contacts)
	svc.now = func() time.Time { return time.Unix(1700000000, 0) }
	svc.ConfigureReadModels(&countingBaseUsers{users: map[int64]domain.User{
		hider:   {ID: hider},
		premium: {ID: premium, PremiumUntil: 1700003600},
		picky:   {ID: picky},
		open:    {ID: open},
	}}, nil)
	set := func(owner int64, rules ...domain.PrivacyRule) {
		t.Helper()
		if _, err := svc.SetRules(ctx, owner, domain.PrivacyKeyStatusTimestamp, rules); err != nil {
			t.Fatalf("set rules for %d: %v", owner, err)
		}
	}
	set(hider, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
	set(premium, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowAll})
	set(picky, domain.PrivacyRule{Kind: domain.PrivacyRuleDisallowUsers, UserIDs: []int64{ownerB}}, domain.PrivacyRule{Kind: domain.PrivacyRuleAllowAll})

	got, err := svc.StatusHiddenByViewers(ctx, []int64{hider, premium, picky, open}, []int64{ownerA, ownerB, hider})
	if err != nil {
		t.Fatalf("StatusHiddenByViewers: %v", err)
	}
	want := map[int64]map[int64]bool{
		hider: {ownerA: true, ownerB: true}, // never itself
		picky: {ownerB: true},
	}
	for _, viewer := range []int64{hider, premium, picky, open} {
		for _, owner := range []int64{ownerA, ownerB, hider} {
			if got[viewer][owner] != want[viewer][owner] {
				t.Fatalf("hidden[%d][%d] = %v, want %v (all: %v)", viewer, owner, got[viewer][owner], want[viewer][owner], got)
			}
		}
	}
}
