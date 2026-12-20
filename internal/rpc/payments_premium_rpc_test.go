package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	appusers "telesrv/internal/app/users"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// stubPremiumPlans is the minimum PremiumService the gift-code storefront
// needs: just a plan catalog.
type stubPremiumPlans struct{ plans []domain.PremiumPlan }

func (s *stubPremiumPlans) BotUserID() int64 { return domain.PremiumBotUser().ID }
func (s *stubPremiumPlans) Plans(context.Context) ([]domain.PremiumPlan, error) {
	return s.plans, nil
}
func (s *stubPremiumPlans) Plan(_ context.Context, months int) (domain.PremiumPlan, error) {
	for _, p := range s.plans {
		if p.Months == months {
			return p, nil
		}
	}
	return domain.PremiumPlan{}, domain.ErrPremiumPlanUnavailable
}
func (s *stubPremiumPlans) IssuePaymentForm(_ context.Context, form domain.PremiumPaymentForm) (domain.PremiumPaymentForm, error) {
	return form, nil
}
func (s *stubPremiumPlans) Purchase(context.Context, domain.PremiumPurchaseRequest) (domain.PremiumPurchaseResult, error) {
	return domain.PremiumPurchaseResult{}, nil
}

// TestPremiumGiftCodeOptionsAreHiddenFromAndroid pins the crash fix: DrKLO's
// GiftSheet builds premium tiers only from fiat options and skips every
// "XTR" one, then reloads the (already cached) options whenever its tier
// list came out empty -- a Stars-only catalog therefore recurses
// updatePremiumTiers -> loadGiftOptions -> updatePremiumTiers until the app
// dies with StackOverflowError as soon as "send a gift" is tapped. Android
// gets an empty catalog; every other client keeps the Stars options.
func TestPremiumGiftCodeOptionsAreHiddenFromAndroid(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	user, err := userStore.Create(ctx, domain.User{AccessHash: 31, Phone: "15550007731", FirstName: "Buyer"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	premium := &stubPremiumPlans{plans: []domain.PremiumPlan{
		{Months: 3, DurationDays: 90, AmountStars: 300, Version: 1, Label: "3 months", Enabled: true},
		{Months: 12, DurationDays: 365, AmountStars: 900, Version: 1, Label: "12 months", Enabled: true},
	}}
	router := New(Config{}, Deps{
		Users:   appusers.NewService(userStore),
		Premium: premium,
	}, zaptest.NewLogger(t), clock.System)

	desktopCtx := WithClientInfo(WithUserID(ctx, user.ID), ClientInfo{Type: ClientTypeTDesktop})
	options, err := router.onPaymentsGetPremiumGiftCodeOptions(desktopCtx, &tg.PaymentsGetPremiumGiftCodeOptionsRequest{})
	if err != nil {
		t.Fatalf("desktop options: %v", err)
	}
	if len(options) != 2 {
		t.Fatalf("desktop options = %d, want one per enabled plan", len(options))
	}
	for _, option := range options {
		if option.Currency != domain.PremiumCurrencyStars || option.Users != 1 {
			t.Fatalf("desktop option = %+v, want a Stars option for one user", option)
		}
	}

	androidCtx := WithClientInfo(WithUserID(ctx, user.ID), ClientInfo{Type: ClientTypeAndroid})
	androidOptions, err := router.onPaymentsGetPremiumGiftCodeOptions(androidCtx, &tg.PaymentsGetPremiumGiftCodeOptionsRequest{})
	if err != nil {
		t.Fatalf("android options: %v", err)
	}
	if len(androidOptions) != 0 {
		t.Fatalf("android options = %+v, want none (DrKLO recurses on Stars-only tiers)", androidOptions)
	}
}

// TestPremiumPromoPeriodOptionsPerClient pins who gets the Premium page's
// Stars plans: TDesktop its own star currency (x100, no bot_url), the
// OwpenGram mobile apps "XTR" in whole Stars with a bot_url per plan on the
// server's link host, iOS only from 13.5 (O10.1 = 13.2 printed "$2.50" and
// had no working button), other clients nothing.
func TestPremiumPromoPeriodOptionsPerClient(t *testing.T) {
	ctx := context.Background()
	userStore := memory.NewUserStore()
	user, err := userStore.Create(ctx, domain.User{AccessHash: 31, Phone: "15550007732", FirstName: "Buyer"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	premium := &stubPremiumPlans{plans: []domain.PremiumPlan{
		{Months: 12, DurationDays: 365, AmountStars: 900, Version: 1, Label: "12 months", Enabled: true},
		{Months: 1, DurationDays: 30, AmountStars: 100, Version: 1, Label: "1 month", Enabled: true},
		{Months: 1, DurationDays: 30, AmountStars: 120, Version: 2, Label: "1 month", Enabled: true},
		{Months: 3, DurationDays: 90, AmountStars: 300, Version: 1, Label: "3 months", Enabled: false},
	}}
	router := New(Config{PublicBaseURL: "https://me.example.org"}, Deps{
		Users:   appusers.NewService(userStore),
		Premium: premium,
	}, zaptest.NewLogger(t), clock.System)
	promoFor := func(info ClientInfo) []tg.PremiumSubscriptionOption {
		t.Helper()
		promo, err := router.onHelpGetPremiumPromo(WithClientInfo(WithUserID(ctx, user.ID), info))
		if err != nil {
			t.Fatalf("promo for %+v: %v", info, err)
		}
		return promo.PeriodOptions
	}

	desktop := promoFor(ClientInfo{Type: ClientTypeTDesktop})
	if len(desktop) != 2 || desktop[0].Currency != tdesktopPremiumPromoCurrency || desktop[0].Amount != 12000 || desktop[0].BotURL != "" {
		t.Fatalf("desktop options = %+v", desktop)
	}

	wantMobile := []tg.PremiumSubscriptionOption{
		{Months: 1, Currency: "XTR", Amount: 120, BotURL: "https://me.example.org/premiumbot?start=buy_1"},
		{Months: 12, Currency: "XTR", Amount: 900, BotURL: "https://me.example.org/premiumbot?start=buy_12"},
	}
	for _, info := range []ClientInfo{
		{Type: ClientTypeAndroid, AppVersion: "12.2.10 (6190)"},
		{Type: ClientTypeIOS, AppVersion: "13.5"},
		{Type: ClientTypeIOS, AppVersion: "14.0.1"},
	} {
		got := promoFor(info)
		if len(got) != len(wantMobile) {
			t.Fatalf("%+v options = %+v, want %+v", info, got, wantMobile)
		}
		for i := range got {
			if got[i].Months != wantMobile[i].Months || got[i].Currency != wantMobile[i].Currency ||
				got[i].Amount != wantMobile[i].Amount || got[i].BotURL != wantMobile[i].BotURL {
				t.Fatalf("%+v option %d = %+v, want %+v", info, i, got[i], wantMobile[i])
			}
		}
	}

	for _, info := range []ClientInfo{
		{Type: ClientTypeIOS, AppVersion: "13.2"},
		{Type: ClientTypeIOS, AppVersion: ""},
		{Type: ClientTypeTWeb},
		{Type: ClientTypeMacOS},
		{},
	} {
		if got := promoFor(info); len(got) != 0 {
			t.Fatalf("%+v options = %+v, want none", info, got)
		}
	}
}

func TestAppVersionAtLeast(t *testing.T) {
	for _, c := range []struct {
		version string
		want    bool
	}{
		{"13.5", true}, {"13.5.1", true}, {"13.10", true}, {"14.0", true}, {"13.5 (31234)", true},
		{"13.4.9", false}, {"13.2", false}, {"12.9", false}, {"13", false}, {"", false}, {"beta", false},
	} {
		if got := appVersionAtLeast(c.version, 13, 5); got != c.want {
			t.Fatalf("appVersionAtLeast(%q) = %v, want %v", c.version, got, c.want)
		}
	}
}
