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

// Telegram-iOS opens its media connections with disableUpdates, so the first
// request on a fresh file-DC key is
// invokeWithoutUpdates(invokeWithLayer(L, initConnection(auth.importAuthorization))):
// the layer selector sits behind a transparent wrapper. Rejecting it with
// CONNECTION_NOT_INITED left every avatar, photo and gift on iOS unloaded.
func TestLayerSelectorBehindTransparentWrapperOnUnprofiledSession(t *testing.T) {
	withLayer := func(layer int) bin.Object {
		return &tg.InvokeWithLayerRequest{
			Layer: layer,
			Query: &tg.InitConnectionRequest{
				APIID: 8, DeviceModel: "iPhone", SystemVersion: "26.0",
				AppVersion: "13.2 (1)", SystemLangCode: "en", LangCode: "en",
				Query: &tg.AuthImportAuthorizationRequest{ID: 42, Bytes: []byte("exported")},
			},
		}
	}
	cases := []struct {
		name    string
		request bin.Encoder
	}{
		{name: "invokeWithoutUpdates", request: &tg.InvokeWithoutUpdatesRequest{Query: withLayer(233)}},
		{name: "invokeAfterMsg+invokeWithoutUpdates", request: &tg.InvokeAfterMsgRequest{MsgID: 7, Query: &tg.InvokeWithoutUpdatesRequest{Query: withLayer(232)}}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router := rpc.New(rpc.Config{DC: 2}, rpc.Deps{}, zaptest.NewLogger(t), clock.System)
			s := New(Options{DC: 2, LayerRPC: router})
			c := &Conn{authKeyID: [8]byte{0x1a, 0x57, 0x7d, byte(i)}, sessionID: 57, metrics: NopMetrics{}}

			request, method, err := s.admitInboundLayerRPC(c, exactLayerRPCBody(t, tc.request))
			if err != nil {
				t.Fatalf("wrapped invokeWithLayer rejected: %v", err)
			}
			if method != "auth.importAuthorization" {
				t.Fatalf("method = %q", method)
			}
			if profile, ok := request.ProfileEvidence(); !ok {
				t.Fatalf("no profile evidence from the wrapped selector (profile %d)", profile)
			}
		})
	}
}

// Without a selector anywhere, an unprofiled session still has to initConnection.
func TestTransparentWrapperWithoutSelectorStillNeedsProfile(t *testing.T) {
	router := rpc.New(rpc.Config{DC: 2}, rpc.Deps{}, zaptest.NewLogger(t), clock.System)
	s := New(Options{DC: 2, LayerRPC: router})
	c := &Conn{authKeyID: [8]byte{0x1a, 0x57, 0x7e}, sessionID: 58, metrics: NopMetrics{}}
	for _, req := range []bin.Encoder{
		&tg.UsersGetFullUserRequest{ID: &tg.InputUserSelf{}},
		&tg.InvokeWithoutUpdatesRequest{Query: &tg.UsersGetFullUserRequest{ID: &tg.InputUserSelf{}}},
		&tg.InvokeWithoutUpdatesRequest{Query: &tg.AuthImportAuthorizationRequest{ID: 42, Bytes: []byte("exported")}},
	} {
		if _, _, err := s.admitInboundLayerRPC(c, exactLayerRPCBody(t, req)); !errors.Is(err, tlprofile.ErrProfileRequired) {
			t.Fatalf("unprofiled %T error = %v, want ErrProfileRequired", req, err)
		}
	}
}
