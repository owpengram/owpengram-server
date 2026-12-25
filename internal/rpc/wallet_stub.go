package rpc

import (
	"context"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tlprofile"
)

// registerWalletStub answers the wallet probes Telegram-iOS sends on every
// start with the protocol's own "nothing here" values. The server runs no TON
// wallet; a NOT_IMPLEMENTED error made the iOS wallet context retry about once
// a second for as long as the app ran, while an empty state is final.
func (r *Router) registerWalletStub(d *tlprofile.Dispatcher) {
	registerRPC[*tg.WalletGetStateRequest](d, tlprofile.SemanticMethodWalletGetState, func(ctx context.Context, _ *tg.WalletGetStateRequest) (any, error) {
		return &tg.WalletStateEmpty{}, nil
	})
	registerRPC[*tg.WalletTonConnectGetSessionsRequest](d, tlprofile.SemanticMethodWalletTonConnectGetSessions, func(ctx context.Context, _ *tg.WalletTonConnectGetSessionsRequest) (any, error) {
		return &tg.WalletTonConnectSessions{Sessions: []tg.TonConnectSession{}}, nil
	})
	registerRPC[*tg.PaymentsGetCurrencyRatesRequest](d, tlprofile.SemanticMethodPaymentsGetCurrencyRates, func(ctx context.Context, _ *tg.PaymentsGetCurrencyRatesRequest) (any, error) {
		return &tg.PaymentsCurrencyRates{Rates: []tg.CurrencyRate{}}, nil
	})
	// tdesktop and Android ask this once per wallet opening; with no legacy
	// wallet here the answer is "no balance" (issue #12 saw NOT_IMPLEMENTED).
	registerRPC[*tg.WalletGetExistingWaltBalanceRequest](d, tlprofile.SemanticMethodWalletGetExistingWaltBalance, func(ctx context.Context, _ *tg.WalletGetExistingWaltBalanceRequest) (any, error) {
		return &tg.WalletExistingBalance{}, nil
	})
}
