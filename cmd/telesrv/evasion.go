package main

import (
	"go.uber.org/zap"

	"telesrv/internal/app/evasion"
	"telesrv/internal/config"
	"telesrv/internal/store/postgres"
	"telesrv/internal/store/postgres/sqlcgen"
)

// newEvasionService builds the login-history / IP-ban service
// (docs/login-history-and-ip-bans.md) from TELESRV_LOGIN_HISTORY_* and
// TELESRV_EVASION_IGNORE_NETWORKS / TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS.
func newEvasionService(cfg config.Config, db sqlcgen.DBTX, logger *zap.Logger) *evasion.Service {
	b := cfg.BanEvasion
	return evasion.New(postgres.NewEvasionStore(db), evasion.Config{
		HistoryEnabled:      b.LoginHistoryEnabled,
		HistoryRetention:    b.LoginHistoryRetention,
		SharedIPMaxAccounts: b.SharedIPMaxAccounts,
		IgnoreNetworks:      b.IgnoreNetworks,
	}, logger)
}
