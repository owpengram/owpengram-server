package users

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// TestUpdateProfileAboutTierLimit: the bio limit is 70 without Premium and
// 140 with it (about_length_limit_*), read from domain.CurrentPremiumLimits.
func TestUpdateProfileAboutTierLimit(t *testing.T) {
	ctx := context.Background()
	store := memory.NewUserStore()
	free, err := store.Create(ctx, domain.User{AccessHash: 1, Phone: "15550000101", FirstName: "Free"})
	if err != nil {
		t.Fatalf("create free: %v", err)
	}
	premium, err := store.Create(ctx, domain.User{AccessHash: 2, Phone: "15550000102", FirstName: "Prem", PremiumUntil: int(time.Now().Add(time.Hour).Unix())})
	if err != nil {
		t.Fatalf("create premium: %v", err)
	}
	svc := NewService(store)
	if _, err := svc.UpdateProfile(ctx, free.ID, domain.UserProfileUpdate{About: strings.Repeat("a", 70), HasAbout: true}); err != nil {
		t.Fatalf("free 70: %v", err)
	}
	if _, err := svc.UpdateProfile(ctx, free.ID, domain.UserProfileUpdate{About: strings.Repeat("a", 71), HasAbout: true}); !errors.Is(err, domain.ErrAboutTooLong) {
		t.Fatalf("free 71 err = %v, want ErrAboutTooLong", err)
	}
	if _, err := svc.UpdateProfile(ctx, premium.ID, domain.UserProfileUpdate{About: strings.Repeat("b", 140), HasAbout: true}); err != nil {
		t.Fatalf("premium 140: %v", err)
	}
	if _, err := svc.UpdateProfile(ctx, premium.ID, domain.UserProfileUpdate{About: strings.Repeat("b", 141), HasAbout: true}); !errors.Is(err, domain.ErrAboutTooLong) {
		t.Fatalf("premium 141 err = %v, want ErrAboutTooLong", err)
	}

	limits := domain.DefaultPremiumLimits()
	limits.AboutLength = domain.PremiumLimitPair{Default: 10, Premium: 20}
	domain.SetPremiumLimits(limits)
	t.Cleanup(domain.ResetPremiumLimits)
	if _, err := svc.UpdateProfile(ctx, free.ID, domain.UserProfileUpdate{About: strings.Repeat("c", 11), HasAbout: true}); !errors.Is(err, domain.ErrAboutTooLong) {
		t.Fatalf("configured free 11 err = %v, want ErrAboutTooLong", err)
	}
}

// TestUpdateProfileExpiredPremiumKeepsLongBio: an account whose Premium
// expired keeps its 140-character bio and can still change its name; only a
// changed bio is held to the free limit.
func TestUpdateProfileExpiredPremiumKeepsLongBio(t *testing.T) {
	ctx := context.Background()
	store := memory.NewUserStore()
	longBio := strings.Repeat("d", 140)
	expired, err := store.Create(ctx, domain.User{AccessHash: 3, Phone: "15550000103", FirstName: "Was", About: longBio, PremiumUntil: int(time.Now().Add(-time.Hour).Unix())})
	if err != nil {
		t.Fatalf("create expired: %v", err)
	}
	svc := NewService(store)
	updated, err := svc.UpdateProfile(ctx, expired.ID, domain.UserProfileUpdate{FirstName: "Renamed", HasFirstName: true})
	if err != nil {
		t.Fatalf("rename with kept long bio: %v", err)
	}
	if updated.About != longBio || updated.FirstName != "Renamed" {
		t.Fatalf("updated = %q / %q, want renamed with the bio kept", updated.FirstName, updated.About)
	}
	if _, err := svc.UpdateProfile(ctx, expired.ID, domain.UserProfileUpdate{About: longBio, HasAbout: true, LastName: "X", HasLastName: true}); err != nil {
		t.Fatalf("resending the unchanged bio: %v", err)
	}
	if _, err := svc.UpdateProfile(ctx, expired.ID, domain.UserProfileUpdate{About: longBio + "e", HasAbout: true}); !errors.Is(err, domain.ErrAboutTooLong) {
		t.Fatalf("changed long bio err = %v, want ErrAboutTooLong", err)
	}
}
