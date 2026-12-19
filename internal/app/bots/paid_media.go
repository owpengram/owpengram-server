package bots

import "telesrv/internal/store"

// PaidMediaStore exposes the paid media purchase store (wave3-paidmedia)
// when the message store provides it, or nil.
func (s *Service) PaidMediaStore() store.PaidMedia {
	if s == nil {
		return nil
	}
	purchases, _ := s.messages.(store.PaidMedia)
	return purchases
}
