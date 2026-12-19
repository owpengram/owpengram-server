package help

import (
	"context"
	"testing"
)

// suggested-money: clients read these keys for the suggest-a-post screens,
// the "channel receives 85%" hint and the delete-paid-post warning.
func TestAppConfigAdvertisesSuggestedPostKeys(t *testing.T) {
	cfg, _, err := NewService(nil, nil).GetAppConfig(context.Background(), 0, 0)
	if err != nil {
		t.Fatalf("GetAppConfig: %v", err)
	}
	values := decodeAppConfigInts(t, cfg)
	want := map[string]float64{
		"stars_suggested_post_amount_min":          5,
		"stars_suggested_post_amount_max":          100000,
		"stars_suggested_post_commission_permille": 850,
		"stars_suggested_post_age_min":             86400,
		"stars_suggested_post_future_min":          300,
		"stars_suggested_post_future_max":          2678400,
	}
	for key, v := range want {
		if got, ok := values[key].(float64); !ok || got != v {
			t.Fatalf("%s = %v, want %v", key, values[key], v)
		}
	}
	if _, ok := values["ton_suggested_post_commission_permille"]; ok {
		t.Fatalf("TON suggested post keys must stay unset: the server has no TON")
	}
}
