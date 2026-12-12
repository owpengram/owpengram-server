package help

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"telesrv/internal/premiumtext"
)

func promoOrderOf(t *testing.T, svc *Service) ([]string, int) {
	t.Helper()
	cfg, _, err := svc.GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(values["premium_promo_order"], &order); err != nil {
		t.Fatalf("premium_promo_order = %s: %v", values["premium_promo_order"], err)
	}
	return order, cfg.Hash
}

func TestAppConfigPremiumPromoOrderListsOnlyDeliveredFeatures(t *testing.T) {
	order, hash := promoOrderOf(t, NewService(nil, nil))
	for _, hidden := range []string{"no_ads", "premium_stickers", "todo", "pm_noforwards", "no_forwards", "folder_tags", "app_icons", "gifts"} {
		if slices.Contains(order, hidden) {
			t.Errorf("premium_promo_order lists %q: %v", hidden, order)
		}
	}
	for _, kept := range []string{"double_limits", "more_upload", "stories", "last_seen", "voice_to_text", "translations",
		"animated_emoji", "emoji_status", "saved_tags", "wallpapers", "profile_badge", "message_privacy",
		"advanced_chat_management", "infinite_reactions", "animated_userpics", "business", "effects", "ai_compose",
		"rich_formatting", "peer_colors", "faster_download"} {
		if !slices.Contains(order, kept) {
			t.Errorf("premium_promo_order misses %q: %v", kept, order)
		}
	}
	// iOS drops the whole list on an id it does not know: every id must be
	// one of premiumtext's known features.
	for _, id := range order {
		if !premiumtext.KnownPromoFeature(id) {
			t.Errorf("premium_promo_order has unknown id %q", id)
		}
	}
	if hash != defaultAppConfigHash {
		t.Errorf("default config hash = %d, want defaultAppConfigHash %d", hash, defaultAppConfigHash)
	}

	// The explicit default changes nothing, so cached clients stay valid.
	same, sameHash := promoOrderOf(t, NewService(nil, nil, WithPremiumPromoHide(premiumtext.DefaultPromoHide)))
	if !slices.Equal(same, order) || sameHash != hash {
		t.Errorf("explicit default = %v/%d, want %v/%d", same, sameHash, order, hash)
	}

	// The operator's list wins and moves the hash.
	all, allHash := promoOrderOf(t, NewService(nil, nil, WithPremiumPromoHide([]string{})))
	if !slices.Contains(all, "no_ads") || !slices.Contains(all, "premium_stickers") || allHash == hash {
		t.Errorf("hide none = %v/%d", all, allHash)
	}
	fewer, fewerHash := promoOrderOf(t, NewService(nil, nil, WithPremiumPromoHide([]string{"no_ads", "premium_stickers", "business"})))
	if slices.Contains(fewer, "business") || !slices.Contains(fewer, "todo") || fewerHash == hash || fewerHash == allHash {
		t.Errorf("hide business = %v/%d", fewer, fewerHash)
	}
}

func TestPremiumPromoSectionVisibleFollowsHideList(t *testing.T) {
	svc := NewService(nil, nil)
	for section, want := range map[string]bool{"no_ads": false, "premium_stickers": false, "double_limits": true, "stories__stealth_mode": true, "no_forwards": false} {
		if got := svc.PremiumPromoSectionVisible(section); got != want {
			t.Errorf("default %q visible = %v, want %v", section, got, want)
		}
	}
	none := NewService(nil, nil, WithPremiumPromoHide([]string{}))
	if !none.PremiumPromoSectionVisible("no_ads") {
		t.Error("hide none: no_ads must be visible")
	}
}
