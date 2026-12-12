package main

import (
	"fmt"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/store"
)

// newCryptoPayService builds the crypto payment receiver with one driver per
// configured chain. Disabled settings give a disabled service (Run returns
// at once, the bot hides "Buy Stars", the admin actions answer disabled).
func newCryptoPayService(settings cryptopay.Settings, st store.CryptoPayStore, log *zap.Logger) (*cryptopay.Service, error) {
	var drivers []cryptopay.Driver
	if settings.Enabled {
		for _, c := range settings.Chains {
			switch c.Kind {
			case "evm":
				drivers = append(drivers, evm.New(c, settings.KeyRoot))
			default:
				return nil, fmt.Errorf("chain %s: no %q driver", c.Key, c.Kind)
			}
		}
	}
	return cryptopay.NewService(settings, st, drivers, cryptopay.WithLogger(log))
}
