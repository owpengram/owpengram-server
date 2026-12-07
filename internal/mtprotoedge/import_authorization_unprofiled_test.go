package mtprotoedge

import (
	"errors"
	"testing"

	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/rpc"
)

// Telegram-iOS moves its login to a file DC with exportAuthorization on the home
// key and a bare auth.importAuthorization on a brand-new key, before any
// initConnection. Rejecting it with CONNECTION_NOT_INITED left every avatar,
// photo and gift on the iOS client unloaded.
func TestNakedImportAuthorizationAdmittedOnUnprofiledSession(t *testing.T) {
	router := rpc.New(rpc.Config{DC: 2}, rpc.Deps{}, zaptest.NewLogger(t), clock.System)
	s := New(Options{DC: 2, LayerRPC: router})
	authKeyID := [8]byte{0x1a, 0x57, 0x7d, 0xad}
	const sessionID = int64(57)
	c := &Conn{authKeyID: authKeyID, sessionID: sessionID, metrics: NopMetrics{}}

	body := exactLayerRPCBody(t, &tg.AuthImportAuthorizationRequest{ID: 42, Bytes: []byte("exported")})
	_, method, err := s.admitInboundLayerRPC(c, body)
	if err != nil {
		t.Fatalf("naked importAuthorization rejected: %v", err)
	}
	if method != "auth.importAuthorization" {
		t.Fatalf("method = %q", method)
	}
	if profile, ok := c.LayerProfile(); ok || profile != 0 {
		t.Fatalf("importAuthorization froze Conn profile = (%d,%v)", profile, ok)
	}
	if layer, ok := router.NegotiatedSessionLayer(authKeyID, sessionID); ok || layer != 0 {
		t.Fatalf("importAuthorization froze session registry = (%d,%v)", layer, ok)
	}

	// Other layer-dependent RPCs still need initConnection on such a session.
	other := exactLayerRPCBody(t, &tg.UsersGetFullUserRequest{ID: &tg.InputUserSelf{}})
	if _, _, err := s.admitInboundLayerRPC(c, other); !errors.Is(err, tlprofile.ErrProfileRequired) {
		t.Fatalf("naked users.getFullUser error = %v, want ErrProfileRequired", err)
	}
}
