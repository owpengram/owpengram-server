package bots

import "telesrv/internal/store"

// wave4-misc: TELESRV_STARREF_ENABLED=false hides the BotFather "Affiliate
// Program" menu. StarRefPrograms itself stays available: held commissions
// are still released and the ledger still names past commissions.

// WithStarRefEnabled sets whether bot affiliate programs are offered
// (default true).
func WithStarRefEnabled(enabled bool) Option {
	return func(s *Service) {
		s.starRefDisabled = !enabled
	}
}

// starRefMenuPrograms is StarRefPrograms for the BotFather menu: nil while
// affiliate programs are off.
func (s *Service) starRefMenuPrograms() store.StarRefPrograms {
	if s == nil || s.starRefDisabled {
		return nil
	}
	return s.StarRefPrograms()
}
