package credkey

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealSecretRoundTrip(t *testing.T) {
	keyText, _ := Generate()
	key, _ := Parse(keyText)
	const secret = "test-provider-secret-0001" // a test value, not a real credential
	sealed, err := SealSecret(key, secret, "nowpayments-api-key")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte(secret)) {
		t.Fatal("secret visible in the sealed data")
	}
	if got, err := OpenSecret(key, sealed, "nowpayments-api-key"); err != nil || got != secret {
		t.Fatalf("open = %q %v", got, err)
	}
	if _, err := OpenSecret(key, sealed, "nowpayments-ipn-secret"); err == nil {
		t.Fatal("opened under another label")
	}
	other, _ := Generate()
	otherKey, _ := Parse(other)
	if _, err := OpenSecret(otherKey, sealed, "nowpayments-api-key"); err == nil {
		t.Fatal("opened with another key")
	}
	if _, err := OpenSecret(key, sealed[:10], "nowpayments-api-key"); err == nil {
		t.Fatal("opened a truncated value")
	}
}

// The key check digest must stay the one the stored credentials were
// written with (the server wallet era), or every server would have to enter
// its NOWPayments credentials again.
func TestCheckDigestIsStable(t *testing.T) {
	if got := Check(make([]byte, 32)); got != "695e235bbb3a55a4" {
		t.Fatalf("Check(zero key) = %s", got)
	}
	key, err := Parse(strings.Repeat("00", 32))
	if err != nil || len(key) != 32 {
		t.Fatalf("parse hex: %v", err)
	}
}

func TestVaultWritesKeyWhenMissing(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("TELESRV_LISTEN=0.0.0.0:2398\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := NewVault("", envFile, nil)
	sealed, check, err := v.SealSecret("nowpayments-ipn-secret", "test-ipn-secret-0001")
	if err != nil || check == "" {
		t.Fatalf("seal: %v", err)
	}
	b, _ := os.ReadFile(envFile)
	if !strings.Contains(string(b), EnvKey+"=") || strings.Contains(string(b), "test-ipn-secret-0001") {
		t.Fatal("the key was not written, or the secret was")
	}
	if got, err := v.OpenSecret("nowpayments-ipn-secret", sealed, check); err != nil || got != "test-ipn-secret-0001" {
		t.Fatalf("open = %q %v", got, err)
	}
	if _, err := v.OpenSecret("nowpayments-ipn-secret", sealed, "other-check"); err == nil {
		t.Fatal("opened with a mismatched key check")
	}
	// A restart without the key cannot open it (and says why).
	if _, err := NewVault("", "", nil).OpenSecret("nowpayments-ipn-secret", sealed, check); err == nil ||
		!strings.Contains(err.Error(), EnvKey) {
		t.Fatalf("no key: %v", err)
	}
	// A garbage key is an error when used, never a panic or a startup failure.
	if _, err := NewVault("not-a-key", "", nil).OpenSecret("nowpayments-ipn-secret", sealed, check); err == nil {
		t.Fatal("opened with a garbage key")
	}
}
