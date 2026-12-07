package rpc

import (
	"testing"
	"time"

	"telesrv/internal/domain"
)

// The current authorization goes out with hash 0 like Telegram's: the iOS
// client finds "This device" by hash == 0, so with the real hash the Devices
// screen showed no session at all.
func TestTgAuthorizationCurrentHasZeroHash(t *testing.T) {
	current := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	other := [8]byte{8, 7, 6, 5, 4, 3, 2, 1}
	now := time.Unix(1_800_000_000, 0)

	got := tgAuthorization(domain.Authorization{AuthKeyID: current, Hash: 12345, CreatedAt: now, ActiveAt: now}, current, int(now.Unix()))
	if !got.Current || got.Hash != 0 {
		t.Fatalf("current authorization: Current=%v Hash=%d, want Current=true Hash=0", got.Current, got.Hash)
	}

	got = tgAuthorization(domain.Authorization{AuthKeyID: other, Hash: 12345, CreatedAt: now, ActiveAt: now}, current, int(now.Unix()))
	if got.Current || got.Hash != 12345 {
		t.Fatalf("other authorization: Current=%v Hash=%d, want Current=false Hash=12345", got.Current, got.Hash)
	}
}
