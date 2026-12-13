package main

import (
	"fmt"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/evm"
	"telesrv/internal/store"
)

// cryptoPayDrivers builds one driver per configured chain.
func cryptoPayDrivers(settings cryptopay.Settings) ([]cryptopay.Driver, error) {
	var drivers []cryptopay.Driver
	if !settings.Enabled {
		return nil, nil
	}
	for _, c := range settings.Chains {
		switch c.Kind {
		case "evm":
			drivers = append(drivers, evm.New(c, settings.KeyRoot))
		default:
			return nil, fmt.Errorf("chain %s: no %q driver", c.Key, c.Kind)
		}
	}
	return drivers, nil
}

// newCryptoPayService builds the crypto payment receiver with one driver per
// configured chain. Disabled settings give a disabled service (Run idles,
// the bot hides "Buy Stars", the admin actions answer disabled). The admin
// panel can change the settings at runtime (Reconfigure builds new drivers
// through the same factory).
func newCryptoPayService(settings cryptopay.Settings, st store.CryptoPayStore, log *zap.Logger) (*cryptopay.Service, error) {
	drivers, err := cryptoPayDrivers(settings)
	if err != nil {
		return nil, err
	}
	return cryptopay.NewService(settings, st, drivers, cryptopay.WithLogger(log), cryptopay.WithDriverFactory(cryptoPayDrivers))
}
