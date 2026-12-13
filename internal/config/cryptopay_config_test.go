package config

import (
	"strings"
	"testing"
)

func TestCryptoPayDisabledByDefault(t *testing.T) {
	disableDefaultConfigFile(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CryptoPay.Enabled || cfg.CryptoPayRaw.Packages != "" || cfg.CryptoPayRaw.Rates != "" || len(cfg.CryptoPayProblems) != 0 {
		t.Fatalf("defaults: enabled=%v raw=%+v problems=%v", cfg.CryptoPay.Enabled, cfg.CryptoPayRaw, cfg.CryptoPayProblems)
	}
}

// Private key material in TELESRV_CRYPTOPAY_XPUB is dropped (never kept in
// the running configuration, never echoed) and reported, but it does not
// stop the messenger from starting.
func TestCryptoPayDropsPrivateKeyMaterialWithoutFailing(t *testing.T) {
	for _, secret := range []string{
		"xprv9s21ZrQH143K3QTDL4LXw2F7HEK3wJUD2nW2nRk4stbPy6cq3jPPqjiChkVvvNKmPGJxWUtg6LnF5kejMRNNU3TGtRBeJgk33yuGBxrMPHi",
		"0x4c0883a69102937d6231471b5dbb6204fe5129617082792ae468d01a3f362318",
		"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about",
	} {
		for _, enabled := range []string{"true", "false"} {
			disableDefaultConfigFile(t)
			t.Setenv("TELESRV_CRYPTOPAY_ENABLED", enabled)
			t.Setenv("TELESRV_CRYPTOPAY_XPUB", secret)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("enabled=%s: Load failed: %v", enabled, err)
			}
			if cfg.CryptoPayRaw.XPub != "" || cfg.CryptoPay.Enabled || len(cfg.CryptoPayProblems) != 1 {
				t.Fatalf("enabled=%s: xpub kept or no problem: enabled=%v problems=%v", enabled, cfg.CryptoPay.Enabled, cfg.CryptoPayProblems)
			}
			if strings.Contains(strings.Join(cfg.CryptoPayProblems, " "), secret[:12]) {
				t.Fatalf("problem echoes the secret: %v", cfg.CryptoPayProblems)
			}
		}
	}
}

// The prod outage of 2026-12-13: TELESRV_CRYPTOPAY_ENABLED=true without an
// xpub in .env (it was saved in the admin panel) stopped the server. Now the
// server starts; the receiver validates .env merged with the panel's
// settings and turns itself off with a reason when they cannot be used.
func TestCryptoPayEnabledWithoutXPubStillStarts(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_CRYPTOPAY_ENABLED", "true")
	t.Setenv("TELESRV_CRYPTOPAY_RATES", "nonsense")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.CryptoPay.Enabled || !cfg.CryptoPayRaw.Enabled || cfg.CryptoPayRaw.Rates != "nonsense" {
		t.Fatalf("enabled=%v raw=%+v", cfg.CryptoPay.Enabled, cfg.CryptoPayRaw)
	}
}

func TestCryptoPayWalletKeyIsRead(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_CRYPTOPAY_WALLET_KEY", " k3y ")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CryptoPayWalletKey != "k3y" {
		t.Fatalf("wallet key = %q", cfg.CryptoPayWalletKey)
	}
}
