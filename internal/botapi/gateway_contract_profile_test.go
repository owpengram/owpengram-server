package botapi

import "telesrv/internal/rpc"

// wave2-profile surfaces the production gateway must keep satisfying (see
// gateway_contract_test.go).
var (
	_ ProfileGatewayService     = (*rpc.Router)(nil)
	_ StarsGatewayService       = (*rpc.Router)(nil)
	_ ForumTopicGatewayService  = (*rpc.Router)(nil)
	_ StickerReadGatewayService = (*rpc.Router)(nil)
)
