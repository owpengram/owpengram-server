package bots

import "telesrv/internal/store"

// StarRefPrograms exposes the affiliate program store (wave3-affiliate) when
// the message store provides it, or nil.
func (s *Service) StarRefPrograms() store.StarRefPrograms {
	if s == nil {
		return nil
	}
	refs, _ := s.messages.(store.StarRefPrograms)
	return refs
}
