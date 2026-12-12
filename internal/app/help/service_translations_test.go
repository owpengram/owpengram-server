package help

import (
	"context"
	"encoding/json"
	"testing"
)

// TestAppConfigTranslations: translations_manual_enabled and
// translations_auto_enabled tell clients whether this server translates.
// Web K hides its translate buttons unless they say "enabled"; Android hides
// them when they say "disabled", so both are always sent.
func TestAppConfigTranslations(t *testing.T) {
	read := func(svc *Service) (map[string]any, int) {
		t.Helper()
		cfg, _, err := svc.GetAppConfig(context.Background(), 0, 0)
		if err != nil {
			t.Fatalf("GetAppConfig: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
			t.Fatalf("app config json invalid: %v", err)
		}
		return decoded, cfg.Hash
	}
	off, offHash := read(NewService(nil, nil))
	if off["translations_manual_enabled"] != "disabled" || off["translations_auto_enabled"] != "disabled" {
		t.Fatalf("without a provider: %v / %v", off["translations_manual_enabled"], off["translations_auto_enabled"])
	}
	on, onHash := read(NewService(nil, nil, WithTranslations(true)))
	if on["translations_manual_enabled"] != "enabled" || on["translations_auto_enabled"] != "enabled" {
		t.Fatalf("with a provider: %v / %v", on["translations_manual_enabled"], on["translations_auto_enabled"])
	}
	if onHash == offHash {
		t.Fatal("enabling translation must change the app config hash")
	}
}
