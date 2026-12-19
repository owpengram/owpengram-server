package rpc

import "telesrv/internal/botapi"

// The router serves wave4-content's business checklist surface.
var _ botapi.BusinessChecklistGatewayService = (*Router)(nil)
