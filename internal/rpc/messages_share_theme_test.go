package rpc

import (
	"context"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"
)

// The iOS QR studio polls messages.getShareThemeBackdrops every 2 seconds
// while the method answers 500, so it must answer with a catalog, and with
// notModified once the client holds the current hash.
func TestMessagesGetShareThemeBackdrops(t *testing.T) {
	r := New(Config{}, Deps{}, zaptest.NewLogger(t), clock.System)
	ctx := WithUserID(context.Background(), 1000000001)

	for _, profile := range []tlprofile.Profile{tlprofile.Profile236, tlprofile.ProfileCanonical} {
		result, method := dispatchExactLayerRPCTest(t, r, ctx, profile, &tg.MessagesGetShareThemeBackdropsRequest{Hash: 0})
		if method != "messages.getShareThemeBackdrops" {
			t.Fatalf("Layer %d: dispatched method = %q", profile, method)
		}
		var out bin.Buffer
		if err := result.Encode(&out); err != nil {
			t.Fatalf("Layer %d: encode: %v", profile, err)
		}
		decoded, err := tg.DecodeShareThemeBackdrops(&out)
		if err != nil {
			t.Fatalf("Layer %d: decode: %v", profile, err)
		}
		full, ok := decoded.(*tg.ShareThemeBackdrops)
		if !ok {
			t.Fatalf("Layer %d: hash 0 answered %T, want *tg.ShareThemeBackdrops", profile, decoded)
		}
		if full.Hash == 0 {
			t.Fatalf("Layer %d: catalog hash is 0; a fresh client would get notModified forever", profile)
		}

		result, _ = dispatchExactLayerRPCTest(t, r, ctx, profile, &tg.MessagesGetShareThemeBackdropsRequest{Hash: full.Hash})
		out.Reset()
		if err := result.Encode(&out); err != nil {
			t.Fatalf("Layer %d: encode cached: %v", profile, err)
		}
		decoded, err = tg.DecodeShareThemeBackdrops(&out)
		if err != nil {
			t.Fatalf("Layer %d: decode cached: %v", profile, err)
		}
		if _, ok := decoded.(*tg.ShareThemeBackdropsNotModified); !ok {
			t.Fatalf("Layer %d: current hash answered %T, want notModified", profile, decoded)
		}
	}
}
