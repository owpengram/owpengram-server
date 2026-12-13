package config

import (
	"strings"
	"testing"
)

func TestCryptoPayNothingByDefault(t *testing.T) {
	disableDefaultConfigFile(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CryptoPayWalletKey != "" || len(cfg.CryptoPayProblems) != 0 {
		t.Fatalf("defaults: key=%q problems=%v", cfg.CryptoPayWalletKey, cfg.CryptoPayProblems)
	}
	for _, w := range cfg.DeprecatedEnvWarnings {
		if strings.Contains(w, "CRYPTOPAY") {
			t.Fatalf("crypto warning without any crypto key: %q", w)
		}
	}
}

// The crypto payment settings moved to the admin panel. A .env that still
// has them (as prod's did: ENABLED, CHAINS, PACKAGES, RATES, an xpub, even
// a seed phrase pasted by mistake) starts normally with one warning that
// names the keys and never echoes a value; the keys are not reported as
// unknown (typo) keys too.
func TestCryptoPayRemovedEnvKeysAreIgnoredWithOneWarning(t *testing.T) {
	secret := "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	file := envSource{
		"TELESRV_CRYPTOPAY_ENABLED":     "true",
		"TELESRV_CRYPTOPAY_CHAINS":      "sepolia",
		"TELESRV_CRYPTOPAY_PACKAGES":    "100:1.99,500:8.99,1000:16.99,2500:39.99",
		"TELESRV_CRYPTOPAY_RATES":       "nonsense",
		"TELESRV_CRYPTOPAY_XPUB":        secret,
		"TELESRV_CRYPTOPAY_RPC_URL":     "",
		"TELESRV_CRYPTOPAY_LATE_WINDOW": "72h",
	}
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_CRYPTOPAY_INVOICE_TTL", "60m")
	cfg, err := loadFromEnv(file)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	var crypto []string
	for _, w := range cfg.DeprecatedEnvWarnings {
		if strings.Contains(w, "CRYPTOPAY") {
			crypto = append(crypto, w)
		}
	}
	if len(crypto) != 1 {
		t.Fatalf("crypto warnings = %q, want exactly one", crypto)
	}
	for _, key := range []string{"TELESRV_CRYPTOPAY_ENABLED", "TELESRV_CRYPTOPAY_CHAINS", "TELESRV_CRYPTOPAY_PACKAGES", "TELESRV_CRYPTOPAY_RATES",
		"TELESRV_CRYPTOPAY_XPUB", "TELESRV_CRYPTOPAY_RPC_URL", "TELESRV_CRYPTOPAY_INVOICE_TTL", "TELESRV_CRYPTOPAY_LATE_WINDOW", "admin panel"} {
		if !strings.Contains(crypto[0], key) {
			t.Fatalf("warning %q does not mention %s", crypto[0], key)
		}
	}
	if strings.Contains(crypto[0], "abandon") || strings.Contains(crypto[0], "nonsense") || strings.Contains(crypto[0], "TELESRV_CRYPTOPAY_TOKENS") {
		t.Fatalf("warning echoes a value or an absent key: %q", crypto[0])
	}
	for _, key := range cfg.UnknownEnvKeys {
		if strings.Contains(key, "CRYPTOPAY") {
			t.Fatalf("removed crypto key reported as unknown: %q", cfg.UnknownEnvKeys)
		}
	}
	if len(cfg.CryptoPayProblems) != 0 {
		t.Fatalf("problems = %v", cfg.CryptoPayProblems)
	}
}

// The two keys that stay in .env are not in the removed list, and no
// removed key is known (so none is ever suggested as a "did you mean").
func TestCryptoPayRemovedKeysAreNotKnown(t *testing.T) {
	for _, key := range removedCryptoPayEnvKeys {
		if _, known := knownEnvKeys[key]; known {
			t.Errorf("%s is still a known key", key)
		}
		if key == "TELESRV_CRYPTOPAY_WALLET_KEY" || key == "TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL" {
			t.Errorf("%s must stay an .env setting", key)
		}
	}
	for _, key := range []string{"TELESRV_CRYPTOPAY_WALLET_KEY", "TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL"} {
		if _, known := knownEnvKeys[key]; !known {
			t.Errorf("%s is not a known key", key)
		}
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
