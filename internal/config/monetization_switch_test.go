package config

import "testing"

// TELESRV_MONETIZATION_ENABLED defaults to on and leaves the single feature
// settings as they are; off forces every covered feature off.
func TestMonetizationSwitch(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_MONETIZATION_ENABLED", "")
	t.Setenv("TELESRV_STARS_STARTING_GRANT", "1000")
	t.Setenv("TELESRV_STARS_MONTHLY_CLAIM_AMOUNT", "100")
	t.Setenv("TELESRV_COLLECTIBLE_USERNAME_SALES_ENABLED", "true")
	t.Setenv("TELESRV_STARREF_ENABLED", "true")
	t.Setenv("TELESRV_WALLET_ENABLED", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.MonetizationEnabled {
		t.Fatal("monetization is off by default")
	}
	if cfg.StarsStartingGrant != 1000 || cfg.StarsMonthlyClaimAmount != 100 || !cfg.CollectibleUsernameSalesEnabled || !cfg.StarRefEnabled || !cfg.WalletEnabled {
		t.Fatalf("switch on changed the feature settings: %+v", []any{cfg.StarsStartingGrant, cfg.StarsMonthlyClaimAmount, cfg.CollectibleUsernameSalesEnabled, cfg.StarRefEnabled, cfg.WalletEnabled})
	}

	t.Setenv("TELESRV_MONETIZATION_ENABLED", "false")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MonetizationEnabled {
		t.Fatal("TELESRV_MONETIZATION_ENABLED=false ignored")
	}
	if cfg.StarsStartingGrant != 0 || cfg.StarsMonthlyClaimAmount != 0 {
		t.Fatalf("free Stars grants still on: starting=%d monthly=%d", cfg.StarsStartingGrant, cfg.StarsMonthlyClaimAmount)
	}
	if cfg.CollectibleUsernameSalesEnabled || cfg.StarRefEnabled || cfg.WalletEnabled {
		t.Fatalf("covered features still on: usernames=%v starref=%v wallet=%v", cfg.CollectibleUsernameSalesEnabled, cfg.StarRefEnabled, cfg.WalletEnabled)
	}
}
