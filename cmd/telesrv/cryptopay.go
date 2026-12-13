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

// newCryptoPayService builds the crypto payment receiver, disabled: the
// settings saved in the admin panel are applied by LoadOverride (Reconfigure
// builds one driver per configured chain through cryptoPayDrivers). While
// disabled Run idles, the bot hides "Buy Stars" and the admin actions answer
// disabled.
func newCryptoPayService(st store.CryptoPayStore, log *zap.Logger) (*cryptopay.Service, error) {
	return cryptopay.NewService(cryptopay.Settings{}, st, nil, cryptopay.WithLogger(log), cryptopay.WithDriverFactory(cryptoPayDrivers))
}
