package botapi

import "telesrv/internal/rpc"

// wave4-misc: the production gateway keeps satisfying the area's surfaces.
var (
	_ MiscChatGatewayService     = (*rpc.Router)(nil)
	_ VerificationGatewayService = (*rpc.Router)(nil)
)

var (
	_ MiscProfileGatewayService = (*rpc.Router)(nil)
	_ OwnedGiftsGatewayService  = (*rpc.Router)(nil)
)

var _ ChatStickerSetGatewayService = (*rpc.Router)(nil)

var _ MySettingsGatewayService = (*rpc.Router)(nil)
