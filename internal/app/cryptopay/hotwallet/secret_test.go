package hotwallet

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"telesrv/internal/store/memory"
)

func TestSealSecretRoundTrip(t *testing.T) {
	keyText, _ := GenerateWalletKey()
	key, _ := ParseWalletKey(keyText)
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
	if _, err := Open(key, sealed, "nowpayments-api-key"); err == nil {
		t.Fatal("a sealed secret opened as a recovery phrase")
	}
	other, _ := GenerateWalletKey()
	otherKey, _ := ParseWalletKey(other)
	if _, err := OpenSecret(otherKey, sealed, "nowpayments-api-key"); err == nil {
		t.Fatal("opened with another key")
	}
	if _, err := OpenSecret(key, sealed[:10], "nowpayments-api-key"); err == nil {
		t.Fatal("opened a truncated value")
	}
}

func TestManagerSealSecretWritesKeyWhenMissing(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("TELESRV_LISTEN=0.0.0.0:2398\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := memory.NewCryptoPayStore(memory.NewStarsStore())
	m := NewManager(st, "", envFile, nil)
	sealed, check, err := m.SealSecret("nowpayments-ipn-secret", "test-ipn-secret-0001")
	if err != nil || check == "" {
		t.Fatalf("seal: %v", err)
	}
	b, _ := os.ReadFile(envFile)
	if !strings.Contains(string(b), WalletKeyEnv+"=") || strings.Contains(string(b), "test-ipn-secret-0001") {
		t.Fatal("the wallet key was not written, or the secret was")
	}
	if got, err := m.OpenSecret("nowpayments-ipn-secret", sealed, check); err != nil || got != "test-ipn-secret-0001" {
		t.Fatalf("open = %q %v", got, err)
	}
	if _, err := m.OpenSecret("nowpayments-ipn-secret", sealed, "other-check"); err == nil {
		t.Fatal("opened with a mismatched key check")
	}
	// A restart without the key cannot open it (and says why).
	if _, err := NewManager(st, "", "", nil).OpenSecret("nowpayments-ipn-secret", sealed, check); err == nil ||
		!strings.Contains(err.Error(), WalletKeyEnv) {
		t.Fatalf("no key: %v", err)
	}
}
