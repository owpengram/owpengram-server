package cryptopay_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hdkey"
)

// accountXPub is a well-formed depth-3 (m/44'/60'/0'-shaped) xpub built from
// the BIP32 test vector 2 master key's chain code and public key.
func accountXPub(t *testing.T) string {
	t.Helper()
	master, err := hdkey.Parse("xpub661MyMwAqRbcFW31YEwpkMuc5THy2PSt5bDMsktWQcFF8syAmRUapSCGu8ED9W6oDMSgv6Zz8idoc4a6mr8BDzTJY47LJhkJ8UB7WEGuduB")
	if err != nil {
		t.Fatal(err)
	}
	return hdkey.New(hdkey.MainnetVersion(), 3, [4]byte{1, 2, 3, 4}, hdkey.HardenedOffset, master.ChainCode, master.PublicKey()).String()
}

func baseRaw(t *testing.T) cryptopay.RawSettings {
	return cryptopay.RawSettings{
		Enabled:      true,
		Chains:       "sepolia",
		XPub:         accountXPub(t),
		Packages:     cryptopay.DefaultPackages,
		Rates:        cryptopay.DefaultRates,
		InvoiceTTL:   time.Hour,
		PollInterval: 5 * time.Second,
		LateWindow:   72 * time.Hour,
	}
}

func TestParseSettingsSepoliaDefaults(t *testing.T) {
	s, err := cryptopay.ParseSettings(baseRaw(t))
	if err != nil {
		t.Fatal(err)
	}
	if !s.Enabled || !s.Testnet() || len(s.Chains) != 1 || len(s.Packages) != 4 || len(s.Coins) != 1 {
		t.Fatalf("settings = %+v", s)
	}
	c := s.Chains[0]
	if c.NetworkID != 11155111 || c.Confirmations != 3 || !strings.HasPrefix(c.RPCURL, "https://") || c.ExplorerURL != "https://sepolia.etherscan.io" {
		t.Fatalf("chain = %+v", c)
	}
	if s.Packages[1] != (cryptopay.Package{Stars: 500, USDCents: 899}) {
		t.Fatalf("packages = %+v", s.Packages)
	}
	if s.KeyRoot == nil || s.KeyRoot.Depth != 4 || !strings.HasPrefix(s.KeyID, "evm:") || strings.Contains(s.KeyID, "xpub") {
		t.Fatalf("key root depth/id: %+v %q", s.KeyRoot, s.KeyID)
	}
}

func TestParseSettingsTokensAndOverrides(t *testing.T) {
	raw := baseRaw(t)
	raw.Chains = "sepolia"
	raw.RPCURL = "sepolia=http://127.0.0.1:8545"
	raw.Confirmations = "5"
	raw.Tokens = "sepolia:USDC:0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238:6"
	raw.Rates = "ETH:2500.5,sepolia:USDC:1"
	s, err := cryptopay.ParseSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Chains[0]
	if c.RPCURL != "http://127.0.0.1:8545" || c.Confirmations != 5 || len(c.Tokens) != 1 || len(s.Coins) != 2 {
		t.Fatalf("chain = %+v coins=%d", c, len(s.Coins))
	}
	if c.Tokens[0].Contract != "0x1c7d4b196cb0c7b01d743fbc6116a902379c7238" || c.Tokens[0].Decimals != 6 {
		t.Fatalf("token = %+v", c.Tokens[0])
	}
}

func TestParseSettingsRejectsPrivateMaterialEvenWhenDisabled(t *testing.T) {
	secrets := []string{
		"xprv9s21ZrQH143K3QTDL4LXw2F7HEK3wJUD2nW2nRk4stbPy6cq3jPPqjiChkVvvNKmPGJxWUtg6LnF5kejMRNNU3TGtRBeJgk33yuGBxrMPHi",
		"tprv8ZgxMBicQKsPd9TeAdPADNnSyH9SSUUbTVeFszDE23Ki6TBB5nCefAdHkK8Fm3qMQR6sHwA56zqRmKmxnHk37JkiFzvncDqoKmPWubu7hDF",
		"0x4c0883a69102937d6231471b5dbb6204fe5129617082792ae468d01a3f362318",
		"4c0883a69102937d6231471b5dbb6204fe5129617082792ae468d01a3f362318",
		"test test test test test test test test test test test junk",
		"5HueCGU8rMjxEXxiPuD5BDku4MkFqeZyd4dZ1jvhTVqvbTLvyTJ",
	}
	for _, secret := range secrets {
		for _, enabled := range []bool{true, false} {
			raw := baseRaw(t)
			raw.Enabled = enabled
			raw.XPub = secret
			_, err := cryptopay.ParseSettings(raw)
			if !errors.Is(err, hdkey.ErrPrivateMaterial) {
				t.Errorf("enabled=%v %.12s...: err = %v, want ErrPrivateMaterial", enabled, secret, err)
			}
			if err != nil && strings.Contains(err.Error(), secret[:10]) {
				t.Errorf("error echoes the secret: %v", err)
			}
		}
	}
}

func TestParseSettingsDisabledNeedsNothing(t *testing.T) {
	s, err := cryptopay.ParseSettings(cryptopay.RawSettings{})
	if err != nil || s.Enabled {
		t.Fatalf("disabled: %+v %v", s, err)
	}
}

func TestParseSettingsRejectsBadValues(t *testing.T) {
	cases := map[string]func(*cryptopay.RawSettings){
		"no xpub": func(r *cryptopay.RawSettings) { r.XPub = "" },
		"master xpub": func(r *cryptopay.RawSettings) {
			r.XPub = "xpub661MyMwAqRbcFW31YEwpkMuc5THy2PSt5bDMsktWQcFF8syAmRUapSCGu8ED9W6oDMSgv6Zz8idoc4a6mr8BDzTJY47LJhkJ8UB7WEGuduB"
		},
		"garbage xpub":  func(r *cryptopay.RawSettings) { r.XPub = "xpub-not-a-key" },
		"unknown chain": func(r *cryptopay.RawSettings) { r.Chains = "dogechain" },
		"mainnet without rpc": func(r *cryptopay.RawSettings) {
			r.Chains = "sepolia,ethereum"
		},
		"bad confirmations": func(r *cryptopay.RawSettings) { r.Confirmations = "0" },
		"http explorer":     func(r *cryptopay.RawSettings) { r.ExplorerURL = "http://sepolia.etherscan.io" },
		"bad rpc scheme":    func(r *cryptopay.RawSettings) { r.RPCURL = "ws://127.0.0.1:8546" },
		"bad package":       func(r *cryptopay.RawSettings) { r.Packages = "100:abc" },
		"dup package":       func(r *cryptopay.RawSettings) { r.Packages = "100:1,100:2" },
		"empty packages":    func(r *cryptopay.RawSettings) { r.Packages = "" },
		"no rate":           func(r *cryptopay.RawSettings) { r.Rates = "BNB:600" },
		"bad token":         func(r *cryptopay.RawSettings) { r.Tokens = "sepolia:USDC:nothex:6" },
		"short ttl":         func(r *cryptopay.RawSettings) { r.InvoiceTTL = time.Minute },
		"zero poll":         func(r *cryptopay.RawSettings) { r.PollInterval = 0 },
	}
	for name, mutate := range cases {
		raw := baseRaw(t)
		mutate(&raw)
		if _, err := cryptopay.ParseSettings(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
