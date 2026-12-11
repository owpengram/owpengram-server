package rpc

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"testing"
	"time"
)

func TestExportAuthTokenRoundTrip(t *testing.T) {
	const userID = int64(1780243201)
	parent := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	token := signExportAuthToken(userID, parent)
	got, gotParent, err := verifyExportAuthToken(token)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got != userID {
		t.Fatalf("got userID %d, want %d", got, userID)
	}
	if gotParent != parent {
		t.Fatalf("got parent %x, want %x", gotParent, parent)
	}
}

func TestExportAuthTokenRejectsTampering(t *testing.T) {
	for _, index := range []int{0, 16} {
		token := signExportAuthToken(1780243201, [8]byte{9})
		token[index] ^= 0xFF
		if _, _, err := verifyExportAuthToken(token); err == nil {
			t.Fatalf("expected token tampered at byte %d to fail verification", index)
		}
	}
}

func TestExportAuthTokenRejectsWrongLength(t *testing.T) {
	if _, _, err := verifyExportAuthToken([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected short token to fail verification")
	}
	// The pre-parent 48-byte layout is never accepted (the HMAC secret is
	// process-lifetime, so such a token cannot exist after an upgrade).
	if _, _, err := verifyExportAuthToken(make([]byte, 48)); err == nil {
		t.Fatal("expected legacy-length token to fail verification")
	}
}

func TestExportAuthTokenRejectsExpired(t *testing.T) {
	// Build a token with an already-past expiry, signed the same way
	// signExportAuthToken does, to exercise the expiry check specifically
	// (as opposed to the HMAC check).
	payload := make([]byte, exportAuthPayloadLen, exportAuthTokenLen)
	binary.BigEndian.PutUint64(payload[0:8], uint64(1780243201))
	binary.BigEndian.PutUint64(payload[8:16], uint64(time.Now().Add(-time.Minute).Unix()))
	mac := hmac.New(sha256.New, exportAuthSecret)
	mac.Write(payload)
	token := mac.Sum(payload)

	if _, _, err := verifyExportAuthToken(token); err == nil {
		t.Fatal("expected expired token to fail verification")
	}
}
