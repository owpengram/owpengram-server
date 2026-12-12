package transcription

import (
	"context"
	"testing"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

func TestTrialCooldownOnlyForExhaustedNonPremium(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	users := memory.NewUserStore()
	free, _ := users.Create(ctx, domain.User{AccessHash: 1, Phone: "15550007301", FirstName: "Free"})
	premium, _ := users.Create(ctx, domain.User{AccessHash: 2, Phone: "15550007302", FirstName: "Premium", PremiumUntil: int(now.Unix() + 3600)})
	trials := memory.NewTranscribeTrialStore()
	c := NewTrialCooldown(users, trials, domain.PremiumGatingLimits{})
	c.now = func() time.Time { return now }

	if until, err := c.TranscribeTrialCooldownUntil(ctx, free.ID); err != nil || until != 0 {
		t.Fatalf("fresh trial cooldown = %d, %v want 0", until, err)
	}
	for i, doc := range []int64{10, 11} {
		for _, u := range []domain.User{free, premium} {
			if _, err := trials.RecordTranscribeTrial(ctx, u.ID, doc, int(now.Unix())-100+i, 2); err != nil {
				t.Fatalf("record: %v", err)
			}
		}
	}
	want := int(now.Unix()) - 100 + domain.TranscribeTrialWindowSeconds
	if until, err := c.TranscribeTrialCooldownUntil(ctx, free.ID); err != nil || until != want {
		t.Fatalf("exhausted trial cooldown = %d, %v want %d", until, err, want)
	}
	if until, err := c.TranscribeTrialCooldownUntil(ctx, premium.ID); err != nil || until != 0 {
		t.Fatalf("premium cooldown = %d, %v want 0", until, err)
	}
	// The cooldown ends with the window.
	c.now = func() time.Time { return time.Unix(int64(want), 0) }
	if until, err := c.TranscribeTrialCooldownUntil(ctx, free.ID); err != nil || until != 0 {
		t.Fatalf("cooldown after the window = %d, %v want 0", until, err)
	}
}
