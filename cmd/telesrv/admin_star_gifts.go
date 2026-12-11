package main

import (
	"context"

	"telesrv/internal/admin"
	stargiftsapp "telesrv/internal/app/stargifts"
	"telesrv/internal/domain"
	"telesrv/internal/rpc"
)

// adminStarGiftCatalog is the admin console's star gift dependency. Every
// catalog method is the star gift service's own; only GrantUnique (the
// "Give gift" action) is routed through rpc.Router.AdminGrantStarGift. That
// path stamps the grant date, the recipient's blocked/unsaved state and the
// sender, delivers plain gifts through the regular send path, and refreshes
// the recipient's gift projection. Calling the service directly skipped all
// of that, so the store rejected every upgraded delivery as "invalid
// collectible definition" and plain gifts never went through either.
var _ admin.StarGiftCatalogService = adminStarGiftCatalog{}

type adminStarGiftCatalog struct {
	*stargiftsapp.Service
	router *rpc.Router
}

func (a adminStarGiftCatalog) GrantUnique(ctx context.Context, req domain.AdminStarGiftGrant) (domain.AdminStarGiftGrantResult, error) {
	return domain.AdminStarGiftGrantResult{}, a.router.AdminGrantStarGift(ctx, req)
}
