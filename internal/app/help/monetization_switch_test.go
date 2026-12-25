package help

import (
	"context"
	"encoding/json"
	"testing"
)

// TELESRV_MONETIZATION_ENABLED=false sends every hide flag, wins over the
// wallet and affiliate switches, keeps the rest of the config and moves the
// hash so cached clients refetch.
func TestAppConfigMonetizationDisabled(t *testing.T) {
	on := NewService(nil, nil, WithClientFeatures(false, true), WithStarRefEnabled(true), WithMonetizationEnabled(true))
	onCfg, _, err := on.GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var onValues map[string]any
	if err := json.Unmarshal(onCfg.JSON, &onValues); err != nil {
		t.Fatal(err)
	}
	if onValues["premium_purchase_blocked"] != false || onValues["stars_purchase_blocked"] != false || onValues["wallet_available"] != true {
		t.Fatalf("monetization on changed the purchase flags: %v %v %v", onValues["premium_purchase_blocked"], onValues["stars_purchase_blocked"], onValues["wallet_available"])
	}

	off := NewService(nil, nil, WithClientFeatures(false, true), WithStarRefEnabled(true), WithMonetizationEnabled(false))
	offCfg, notModified, err := off.GetAppConfig(context.Background(), 0, onCfg.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if notModified || offCfg.Hash == onCfg.Hash {
		t.Fatalf("switching monetization off kept hash %d (notModified=%v)", offCfg.Hash, notModified)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(offCfg.JSON, &values); err != nil {
		t.Fatal(err)
	}
	for _, item := range monetizationOffAppConfig {
		if got := string(values[item.key]); got != item.value {
			t.Errorf("%s = %s, want %s", item.key, got, item.value)
		}
	}
	// The limits whose 0 crashes or breaks client sliders keep their values.
	for _, key := range []string{"stars_paid_reaction_amount_max", "stars_subscription_amount_max", "stars_paid_post_amount_max"} {
		if string(values[key]) == "0" {
			t.Errorf("%s was zeroed", key)
		}
		if _, ok := values[key]; !ok {
			t.Errorf("%s dropped from the config", key)
		}
	}
	if _, ok := values["premium_bot_username"]; !ok {
		t.Fatal("base keys lost in the overlay")
	}
}
