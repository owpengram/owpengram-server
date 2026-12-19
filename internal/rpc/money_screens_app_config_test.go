package rpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/app/help"
	"telesrv/internal/domain"
	"telesrv/internal/store/memory"
)

// money-screens: the crypto checkout keys of help.getAppConfig.

func TestStarsSellRateUsesCheapestPackagePerStar(t *testing.T) {
	// fakeCryptoTopup sells 100 for $1.99 and 500 for $8.99: 500 is cheaper
	// per Star, 899 cents per 500 Stars = 1798 cents per 1000 Stars.
	if got := starsSellRateX1000(&fakeCryptoTopup{enabled: true}); got != 1798 {
		t.Fatalf("sell rate = %d, want 1798", got)
	}
	if got := starsSellRateX1000(nil); got != 0 {
		t.Fatalf("sell rate without service = %d, want 0", got)
	}
}

func appConfigValues(t *testing.T, cfg domain.AppConfig) map[string]json.RawMessage {
	t.Helper()
	values := map[string]json.RawMessage{}
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		t.Fatalf("decode app config: %v", err)
	}
	return values
}

func TestCryptoStarsAppConfigOverlay(t *testing.T) {
	base := domain.AppConfig{Client: "tdesktop", Hash: 39, JSON: []byte(`{"a":1,"stars_usd_sell_rate_x1000":5}`)}

	if got := withCryptoStarsAppConfig(base, nil); got.Hash != base.Hash || string(got.JSON) != string(base.JSON) {
		t.Fatalf("without crypto service the config changed: %+v", got)
	}

	on := withCryptoStarsAppConfig(base, &fakeCryptoTopup{enabled: true})
	values := appConfigValues(t, on)
	if string(values["stars_usd_sell_rate_x1000"]) != "1798" || string(values["stars_gifts_enabled"]) != "true" || string(values["a"]) != "1" {
		t.Fatalf("crypto on: %s", on.JSON)
	}
	if _, ok := values["stars_usd_withdraw_rate_x1000"]; ok {
		t.Fatalf("crypto on: withdraw rate must not be sent: %s", on.JSON)
	}

	off := withCryptoStarsAppConfig(base, &fakeCryptoTopup{enabled: false})
	values = appConfigValues(t, off)
	if _, ok := values["stars_usd_sell_rate_x1000"]; ok || string(values["stars_gifts_enabled"]) != "false" {
		t.Fatalf("crypto off: %s", off.JSON)
	}

	if on.Hash == base.Hash || off.Hash == base.Hash || on.Hash == off.Hash || on.Hash <= 0 || off.Hash <= 0 {
		t.Fatalf("hashes must move and differ: base %d on %d off %d", base.Hash, on.Hash, off.Hash)
	}
	if again := withCryptoStarsAppConfig(base, &fakeCryptoTopup{enabled: true}); again.Hash != on.Hash {
		t.Fatalf("hash not deterministic: %d vs %d", again.Hash, on.Hash)
	}
}

func TestHelpGetAppConfigCarriesCryptoStarsKeys(t *testing.T) {
	helpStore := memory.NewHelpStore()
	crypto := &fakeCryptoTopup{enabled: true}
	r := New(Config{}, Deps{
		Help:      help.NewService(helpStore, helpStore),
		CryptoPay: crypto,
	}, zaptest.NewLogger(t), clock.System)
	ctx := WithUserID(context.Background(), 1000020)
	var authKeyID [8]byte
	authKeyID[0] = 2

	call := func(hash int) bin.Encoder {
		t.Helper()
		var b bin.Buffer
		if err := (&tg.HelpGetAppConfigRequest{Hash: hash}).Encode(&b); err != nil {
			t.Fatal(err)
		}
		enc, err := r.Dispatch(ctx, authKeyID, 7, &b)
		if err != nil {
			t.Fatalf("help.getAppConfig: %v", err)
		}
		return enc
	}
	cfg, ok := call(0).(*tg.HelpAppConfig)
	if !ok {
		t.Fatalf("help.getAppConfig did not return helpAppConfig")
	}
	obj, ok := cfg.Config.(*tg.JSONObject)
	if !ok {
		t.Fatalf("config = %T", cfg.Config)
	}
	got := map[string]tg.JSONValueClass{}
	for _, kv := range obj.Value {
		got[kv.Key] = kv.Value
	}
	if n, ok := got["stars_usd_sell_rate_x1000"].(*tg.JSONNumber); !ok || n.Value != 1798 {
		t.Fatalf("stars_usd_sell_rate_x1000 = %#v", got["stars_usd_sell_rate_x1000"])
	}
	if b, ok := got["stars_gifts_enabled"].(*tg.JSONBool); !ok || !b.Value {
		t.Fatalf("stars_gifts_enabled = %#v", got["stars_gifts_enabled"])
	}
	if n, ok := got["stars_subscription_amount_max"].(*tg.JSONNumber); !ok || n.Value != domain.StarsSubscriptionMaxAmount {
		t.Fatalf("stars_subscription_amount_max = %#v", got["stars_subscription_amount_max"])
	}
	if _, ok := call(cfg.Hash).(*tg.HelpAppConfigNotModified); !ok {
		t.Fatalf("same hash must answer notModified")
	}
	// The admin turns crypto payments off: the cached hash is stale now.
	crypto.enabled = false
	cfg2, ok := call(cfg.Hash).(*tg.HelpAppConfig)
	if !ok || cfg2.Hash == cfg.Hash {
		t.Fatalf("crypto off must change the config hash")
	}
}
