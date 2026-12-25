package main

import (
	"go.uber.org/zap"

	"telesrv/internal/app/evasion"
	"telesrv/internal/config"
	"telesrv/internal/store/postgres"
	"telesrv/internal/store/postgres/sqlcgen"
)

// newEvasionService builds the ban-evasion engine (docs/ban-evasion.md) from
// TELESRV_LOGIN_HISTORY_* / TELESRV_EVASION_* / TELESRV_SIGNUP_LIMIT_* /
// TELESRV_MEMBER_ADD_LIMIT_PER_DAY. The automatic freeze needs an appeal URL:
// the public site, else the public base URL.
func newEvasionService(cfg config.Config, db sqlcgen.DBTX, logger *zap.Logger) *evasion.Service {
	b := cfg.BanEvasion
	appealURL := cfg.PublicSiteURL
	if appealURL == "" {
		appealURL = cfg.PublicBaseURL
	}
	return evasion.New(postgres.NewEvasionStore(db), evasion.Config{
		HistoryEnabled:       b.LoginHistoryEnabled,
		HistoryRetention:     b.LoginHistoryRetention,
		LinkingEnabled:       b.LinkingEnabled,
		FlagScore:            b.FlagScore,
		RestrictScore:        b.RestrictScore,
		FreezeScore:          b.FreezeScore,
		SharedIPMaxAccounts:  b.SharedIPMaxAccounts,
		IgnoreNetworks:       b.IgnoreNetworks,
		SignupLimitPerIP:     b.SignupLimitPerIP,
		SignupLimitPerSubnet: b.SignupLimitPerSubnet,
		MemberAddLimitPerDay: b.MemberAddLimitPerDay,
		DefaultAppealURL:     appealURL,
	}, logger)
}
