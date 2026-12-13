package procctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReadEnvGroupsSensitiveFlag guards against sensitiveKeyRe false-positive
// matches on the word "SECRET" in a name that means Telegram's secret-chat
// feature, not a credential (e.g. TELESRV_SECRET_CHAT_DELETE_FILE_AFTER_DOWNLOAD),
// while still flagging real credential-shaped names as sensitive.
func TestReadEnvGroupsSensitiveFlag(t *testing.T) {
	root := t.TempDir()
	tmpl := "## Storage & Media -- test group\n" +
		"# desc\n" +
		"TELESRV_SECRET_CHAT_DELETE_FILE_AFTER_DOWNLOAD=true\n" +
		"# desc\n" +
		"TELESRV_ADMIN_PASSWORD=\n" +
		"# desc\n" +
		"TELESRV_BOT_API_KEY=\n" +
		"# desc\n" +
		"# TELESRV_CRYPTOPAY_WALLET_KEY=\n" +
		"# desc\n" +
		"# TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL=\n"
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte(tmpl), 0o644); err != nil {
		t.Fatalf("write .env.example: %v", err)
	}

	groups, err := NewManager(root).ReadEnvGroups()
	if err != nil {
		t.Fatalf("ReadEnvGroups: %v", err)
	}
	got := map[string]bool{}
	for _, g := range groups {
		for _, f := range g.Fields {
			got[f.Key] = f.Sensitive
		}
	}

	if got["TELESRV_SECRET_CHAT_DELETE_FILE_AFTER_DOWNLOAD"] {
		t.Errorf("TELESRV_SECRET_CHAT_DELETE_FILE_AFTER_DOWNLOAD marked sensitive, want not (it's a boolean toggle, not a credential)")
	}
	if !got["TELESRV_ADMIN_PASSWORD"] {
		t.Errorf("TELESRV_ADMIN_PASSWORD not marked sensitive, want sensitive")
	}
	if !got["TELESRV_BOT_API_KEY"] {
		t.Errorf("TELESRV_BOT_API_KEY not marked sensitive, want sensitive")
	}
	if sensitive, ok := got["TELESRV_CRYPTOPAY_WALLET_KEY"]; !ok || !sensitive {
		t.Errorf("TELESRV_CRYPTOPAY_WALLET_KEY not marked sensitive (listed=%v), want sensitive", ok)
	}
	if sensitive, ok := got["TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL"]; !ok || sensitive {
		t.Errorf("TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL listed=%v sensitive=%v, want listed and not sensitive", ok, sensitive)
	}
}

// The real .env.example's crypto payments group lists only the server
// wallet's key (masked) and the checkout URL: everything else is configured
// in the admin panel.
func TestEnvExampleCryptoGroupHasOnlyWalletKeyAndCheckoutURL(t *testing.T) {
	tmpl, err := os.ReadFile(filepath.Join("..", "..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".env.example"), tmpl, 0o644); err != nil {
		t.Fatal(err)
	}
	groups, err := NewManager(root).ReadEnvGroups()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	sensitive := map[string]bool{}
	for _, g := range groups {
		for _, f := range g.Fields {
			if strings.HasPrefix(f.Key, "TELESRV_CRYPTOPAY_") {
				keys = append(keys, g.Title+"/"+f.Key)
				sensitive[f.Key] = f.Sensitive
			}
		}
	}
	want := "Crypto payments/TELESRV_CRYPTOPAY_WALLET_KEY,Crypto payments/TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL"
	if got := strings.Join(keys, ","); got != want {
		t.Fatalf("crypto keys = %s, want %s", got, want)
	}
	if !sensitive["TELESRV_CRYPTOPAY_WALLET_KEY"] || sensitive["TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL"] {
		t.Fatalf("sensitive = %v", sensitive)
	}
}
