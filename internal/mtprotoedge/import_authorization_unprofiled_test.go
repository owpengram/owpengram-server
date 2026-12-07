package mtprotoedge

import (
	"errors"
	"testing"

	"github.com/owpengram/owpengram-td/bin"
	"github.com/owpengram/owpengram-td/clock"
	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
	"go.uber.org/zap/zaptest"

	"telesrv/internal/rpc"
)

// Telegram-iOS moves its login to a file DC with exportAuthorization on the home
// key and invokeWithoutUpdates(auth.importAuthorization) on a brand-new key,
// before any initConnection. Rejecting it with CONNECTION_NOT_INITED left every
// avatar, photo and gift on the iOS client unloaded.
func TestNakedImportAuthorizationAdmittedOnUnprofiledSession(t *testing.T) {
	importReq := &tg.AuthImportAuthorizationRequest{ID: 42, Bytes: []byte("exported")}
	cases := []struct {
		name    string
		request bin.Encoder
	}{
		{name: "naked", request: importReq},
		{name: "invokeWithoutUpdates", request: &tg.InvokeWithoutUpdatesRequest{Query: importReq}},
		{name: "invokeAfterMsg+invokeWithoutUpdates", request: &tg.InvokeAfterMsgRequest{MsgID: 7, Query: &tg.InvokeWithoutUpdatesRequest{Query: importReq}}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := rpc.New(rpc.Config{DC: 2}, rpc.Deps{}, zaptest.NewLogger(t), clock.System)
			s := New(Options{DC: 2, LayerRPC: router})
			authKeyID := [8]byte{0x1a, 0x57, 0x7d, byte(i)}
			const sessionID = int64(57)
			c := &Conn{authKeyID: authKeyID, sessionID: sessionID, metrics: NopMetrics{}}

			_, method, err := s.admitInboundLayerRPC(c, exactLayerRPCBody(t, tc.request))
			if err != nil {
				t.Fatalf("importAuthorization rejected: %v", err)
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
			for _, other := range []bin.Encoder{
				&tg.UsersGetFullUserRequest{ID: &tg.InputUserSelf{}},
				&tg.InvokeWithoutUpdatesRequest{Query: &tg.UsersGetFullUserRequest{ID: &tg.InputUserSelf{}}},
			} {
				if _, _, err := s.admitInboundLayerRPC(c, exactLayerRPCBody(t, other)); !errors.Is(err, tlprofile.ErrProfileRequired) {
					t.Fatalf("unprofiled users.getFullUser error = %v, want ErrProfileRequired", err)
				}
			}
		})
	}
}
