package premiumtext

import (
	"slices"
	"testing"

	"telesrv/internal/domain"
)

func TestPromoOrderDropsHiddenFeatures(t *testing.T) {
	order := PromoOrder(DefaultPromoHide)
	for _, id := range DefaultPromoHide {
		if slices.Contains(order, id) {
			t.Errorf("default order lists hidden %q", id)
		}
	}
	if len(order) != len(promoFeatures)-len(DefaultPromoHide) {
		t.Errorf("default order = %d ids, want %d", len(order), len(promoFeatures)-len(DefaultPromoHide))
	}
	if got := PromoOrder(nil); !slices.Equal(got, promoFeatures) {
		t.Errorf("hide nothing = %v", got)
	}
}

func TestParsePromoHide(t *testing.T) {
	if got, err := ParsePromoHide([]string{" No_Ads ", "premium_stickers", "no_ads"}); err != nil || !slices.Equal(got, []string{"no_ads", "premium_stickers"}) {
		t.Errorf("parse = %v, %v", got, err)
	}
	if got, err := ParsePromoHide([]string{"none"}); err != nil || len(got) != 0 || got == nil {
		t.Errorf("none = %#v, %v", got, err)
	}
	for _, bad := range [][]string{{"no_adz"}, {"gifts"}, {"none", "no_ads"}} {
		if _, err := ParsePromoHide(bad); err == nil {
			t.Errorf("ParsePromoHide(%v) accepted", bad)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[int64]string{
		256 << 20:  "256 MB",
		1 << 30:    "1 GB",
		2 << 30:    "2 GB",
		1536 << 20: "1536 MB",
		100:        "1 MB",
	} {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestLimitsNormalizedAndFingerprint(t *testing.T) {
	if got := (Limits{}).Normalized(); got != DefaultLimits() {
		t.Errorf("zero limits normalized = %+v", got)
	}
	a, b := DefaultLimits(), DefaultLimits()
	b.DialogFilters.Premium++
	if a.Fingerprint() == b.Fingerprint() {
		t.Error("fingerprint ignores a changed limit")
	}
	if a.Fingerprint() != (Limits{}).Fingerprint() {
		t.Error("fingerprint differs for equivalent limits")
	}
}

func TestLimitsFollowTheEnforcedLimits(t *testing.T) {
	if Current() != DefaultLimits() {
		t.Fatal("Current() without installed limits differs from the defaults")
	}
	d := DefaultLimits()
	if d.Channels != (domain.PremiumLimitPair{Default: 500, Premium: 1000}) ||
		d.UploadMaxFileBytes.Default != 256<<20 || d.UploadMaxFileBytes.Premium != 1<<30 ||
		d.Reactions != (domain.PremiumLimitPair{Default: 1, Premium: 3}) ||
		d.AITones != (domain.PremiumLimitPair{Default: 5, Premium: 20}) ||
		d.Accounts != (domain.PremiumLimitPair{Default: 3, Premium: 4}) {
		t.Fatalf("default limits = %+v", d)
	}
	installed := domain.DefaultPremiumLimits()
	installed.PublicChannels = domain.PremiumLimitPair{Default: 2, Premium: 9}
	domain.SetPremiumLimits(installed)
	t.Cleanup(domain.ResetPremiumLimits)
	if got := Current().PublicChannels; got != installed.PublicChannels {
		t.Fatalf("Current().PublicChannels = %+v, want %+v", got, installed.PublicChannels)
	}
	if Current().Fingerprint() == DefaultLimits().Fingerprint() {
		t.Fatal("fingerprint ignores an installed limit")
	}
}
