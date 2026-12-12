package config

import (
	"errors"
	"strings"
	"testing"

	"telesrv/internal/app/cryptopay/hdkey"
)

func TestCryptoPayDisabledByDefault(t *testing.T) {
	disableDefaultConfigFile(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CryptoPay.Enabled {
		t.Fatal("crypto payments enabled by default")
	}
}

func TestCryptoPayRejectsPrivateKeyMaterial(t *testing.T) {
	for _, secret := range []string{
		"xprv9s21ZrQH143K3QTDL4LXw2F7HEK3wJUD2nW2nRk4stbPy6cq3jPPqjiChkVvvNKmPGJxWUtg6LnF5kejMRNNU3TGtRBeJgk33yuGBxrMPHi",
		"0x4c0883a69102937d6231471b5dbb6204fe5129617082792ae468d01a3f362318",
		"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about",
	} {
		for _, enabled := range []string{"true", "false"} {
			disableDefaultConfigFile(t)
			t.Setenv("TELESRV_CRYPTOPAY_ENABLED", enabled)
			t.Setenv("TELESRV_CRYPTOPAY_XPUB", secret)
			_, err := Load()
			if !errors.Is(err, hdkey.ErrPrivateMaterial) {
				t.Fatalf("enabled=%s: err = %v, want ErrPrivateMaterial", enabled, err)
			}
			if strings.Contains(err.Error(), secret[:12]) {
				t.Fatalf("error echoes the secret: %v", err)
			}
		}
	}
}

func TestCryptoPayEnabledNeedsAnXPub(t *testing.T) {
	disableDefaultConfigFile(t)
	t.Setenv("TELESRV_CRYPTOPAY_ENABLED", "true")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TELESRV_CRYPTOPAY_XPUB") {
		t.Fatalf("err = %v", err)
	}
}
