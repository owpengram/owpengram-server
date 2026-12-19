package help

import (
	"context"
	"encoding/json"
	"testing"
)

// wave4-misc: TELESRV_STARREF_ENABLED=false sends both affiliate keys as
// false and moves the hash; the default keeps them true and the hash as is.
func TestAppConfigStarRefSwitch(t *testing.T) {
	get := func(opts ...Option) (map[string]any, int) {
		t.Helper()
		cfg, _, err := NewService(nil, nil, opts...).GetAppConfig(context.Background(), 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(cfg.JSON, &decoded); err != nil {
			t.Fatal(err)
		}
		return decoded, cfg.Hash
	}
	on, onHash := get()
	explicit, explicitHash := get(WithStarRefEnabled(true))
	off, offHash := get(WithStarRefEnabled(false))
	for _, key := range []string{"starref_program_allowed", "starref_connect_allowed"} {
		if on[key] != true || explicit[key] != true {
			t.Fatalf("%s on = %v / %v", key, on[key], explicit[key])
		}
		if off[key] != false {
			t.Fatalf("%s off = %v", key, off[key])
		}
	}
	if onHash != explicitHash || offHash == onHash {
		t.Fatalf("hashes on=%d explicit=%d off=%d", onHash, explicitHash, offHash)
	}
	if _, ok := off["premium_bot_username"]; !ok {
		t.Fatal("base keys lost in the overlay")
	}
}
