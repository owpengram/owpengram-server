package config

import (
	"os"
	"strings"
)

// removedCryptoPayEnvKeys are the crypto payment settings that used to live
// in .env, all for the server's own receiver (chains, RPC, xpub, rates,
// timing), which was removed: crypto payments go through NOWPayments only.
// Nothing reads them any more; a server whose .env still has them starts
// normally and logs one warning (removedCryptoPayEnvWarning).
// They are kept out of knownEnvKeys (deprecatedEnvKeys), so no "did you
// mean" hint suggests one and they are not reported as unknown keys too.
//
// Only TELESRV_CRYPTOPAY_WALLET_KEY (now the NOWPayments credentials key)
// and TELESRV_CRYPTOPAY_CHECKOUT_BASE_URL remain .env settings.
var removedCryptoPayEnvKeys = []string{
	"TELESRV_CRYPTOPAY_ENABLED",
	"TELESRV_CRYPTOPAY_CHAINS",
	"TELESRV_CRYPTOPAY_RPC_URL",
	"TELESRV_CRYPTOPAY_XPUB",
	"TELESRV_CRYPTOPAY_CONFIRMATIONS",
	"TELESRV_CRYPTOPAY_EXPLORER_URL",
	"TELESRV_CRYPTOPAY_TOKENS",
	"TELESRV_CRYPTOPAY_PACKAGES",
	"TELESRV_CRYPTOPAY_RATES",
	"TELESRV_CRYPTOPAY_INVOICE_TTL",
	"TELESRV_CRYPTOPAY_POLL_INTERVAL",
	"TELESRV_CRYPTOPAY_LATE_WINDOW",
}

// removedCryptoPayEnvWarning is one warning line naming the removed keys
// that are still set in the process environment or the config file (even
// empty), "" when none is. Values are never echoed: TELESRV_CRYPTOPAY_XPUB
// or TELESRV_CRYPTOPAY_RPC_URL may hold something sensitive.
func removedCryptoPayEnvWarning(file envSource) string {
	var found []string
	for _, key := range removedCryptoPayEnvKeys {
		_, inEnv := os.LookupEnv(key)
		_, inFile := file[key]
		if inEnv || inFile {
			found = append(found, key)
		}
	}
	if len(found) == 0 {
		return ""
	}
	return strings.Join(found, ", ") + ": ignored, configure crypto payments in the admin panel " +
		"(Economy > Crypto payments, Advanced); remove these lines from .env"
}
