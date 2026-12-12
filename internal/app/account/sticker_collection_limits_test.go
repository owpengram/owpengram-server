package account

import (
	"context"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func newStickerLimitService(t *testing.T, premiumUntil int) (*Service, *memory.PasswordStore, int64) {
	t.Helper()
	users := memory.NewUserStore()
	u, err := users.Create(context.Background(), domain.User{Phone: "15550001001", FirstName: "Gif", PremiumUntil: premiumUntil})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	stickers := memory.NewPasswordStore()
	return NewService(stickers, WithStickerCollections(stickers), WithUsers(users)), stickers, u.ID
}

func collectionIDs(t *testing.T, store *memory.PasswordStore, userID int64, kind domain.StickerCollectionKind) []int64 {
	t.Helper()
	items, err := store.ListStickerCollection(context.Background(), userID, kind, 0)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	out := make([]int64, 0, len(items))
	for _, item := range items {
		out = append(out, item.DocumentID)
	}
	return out
}

func saveDocs(t *testing.T, svc *Service, userID int64, kind domain.StickerCollectionKind, from, to int64) {
	t.Helper()
	for id := from; id <= to; id++ {
		if err := svc.SaveStickerCollectionItem(context.Background(), userID, kind, id, false, int(id)); err != nil {
			t.Fatalf("save %d: %v", id, err)
		}
	}
}

// TestStickerCollectionTierLimits: faved stickers 5/10 and saved GIFs
// 200/400 by default; at the limit one more replaces the oldest.
func TestStickerCollectionTierLimits(t *testing.T) {
	future := int(time.Now().Add(24 * time.Hour).Unix())
	for _, tc := range []struct {
		name         string
		kind         domain.StickerCollectionKind
		premiumUntil int
		want         int
	}{
		{"faved free", domain.StickerCollectionFaved, 0, 5},
		{"faved premium", domain.StickerCollectionFaved, future, 10},
		{"gifs free", domain.StickerCollectionGif, 0, 200},
		{"gifs premium", domain.StickerCollectionGif, future, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, userID := newStickerLimitService(t, tc.premiumUntil)
			saveDocs(t, svc, userID, tc.kind, 1, int64(tc.want))
			if got := collectionIDs(t, store, userID, tc.kind); len(got) != tc.want {
				t.Fatalf("at limit: %d items, want %d", len(got), tc.want)
			}
			saveDocs(t, svc, userID, tc.kind, int64(tc.want)+1, int64(tc.want)+1)
			got := collectionIDs(t, store, userID, tc.kind)
			if len(got) != tc.want || got[0] != int64(tc.want)+1 || got[len(got)-1] != 2 {
				t.Fatalf("one over limit: %d items, newest %d, oldest %d; want %d, %d, 2", len(got), got[0], got[len(got)-1], tc.want, tc.want+1)
			}
		})
	}
}

// TestStickerCollectionExpiredPremiumKeepsItems: an account whose Premium
// expired keeps the 10 faved stickers / 400 GIFs it saved; adding one more
// replaces only the oldest, it never trims down to the free limit.
func TestStickerCollectionExpiredPremiumKeepsItems(t *testing.T) {
	for _, tc := range []struct {
		kind    domain.StickerCollectionKind
		premium int
	}{
		{domain.StickerCollectionFaved, 10},
		{domain.StickerCollectionGif, 400},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			svc, store, userID := newStickerLimitService(t, 0)
			ctx := context.Background()
			// Saved while Premium was active (store capped at the premium tier).
			for id := int64(1); id <= int64(tc.premium); id++ {
				if err := store.SaveStickerCollectionItem(ctx, userID, tc.kind, id, false, int(id), tc.premium); err != nil {
					t.Fatalf("seed %d: %v", id, err)
				}
			}
			// Re-saving an existing item moves it up without dropping anything.
			saveDocs(t, svc, userID, tc.kind, 3, 3)
			if got := collectionIDs(t, store, userID, tc.kind); len(got) != tc.premium || got[0] != 3 {
				t.Fatalf("re-save: %d items, newest %d; want %d, 3", len(got), got[0], tc.premium)
			}
			saveDocs(t, svc, userID, tc.kind, 1000, 1000)
			got := collectionIDs(t, store, userID, tc.kind)
			if len(got) != tc.premium || got[0] != 1000 {
				t.Fatalf("expired premium add: %d items, newest %d; want %d, 1000", len(got), got[0], tc.premium)
			}
			// Unsaving still works and frees a slot below the old size.
			if err := svc.SaveStickerCollectionItem(ctx, userID, tc.kind, 1000, true, 0); err != nil {
				t.Fatalf("unsave: %v", err)
			}
			if got := collectionIDs(t, store, userID, tc.kind); len(got) != tc.premium-1 {
				t.Fatalf("after unsave: %d items, want %d", len(got), tc.premium-1)
			}
		})
	}
}

// TestStickerCollectionConfiguredLimits: the limits come from
// domain.CurrentPremiumLimits (TELESRV_STICKERS_FAVED_LIMIT_* /
// TELESRV_SAVED_GIFS_LIMIT_*).
func TestStickerCollectionConfiguredLimits(t *testing.T) {
	limits := domain.DefaultPremiumLimits()
	limits.FavedStickers = domain.PremiumLimitPair{Default: 2, Premium: 3}
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)
	svc, store, userID := newStickerLimitService(t, 0)
	saveDocs(t, svc, userID, domain.StickerCollectionFaved, 1, 4)
	if got := collectionIDs(t, store, userID, domain.StickerCollectionFaved); len(got) != 2 || got[0] != 4 || got[1] != 3 {
		t.Fatalf("faved = %v, want [4 3]", got)
	}
}
