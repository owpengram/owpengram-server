package bots

import "telesrv/internal/store"

// StarsInvoiceLinks exposes the invoice-link store (wave3-money) when the
// message store provides it, or nil.
func (s *Service) StarsInvoiceLinks() store.StarsInvoiceLinks {
	if s == nil {
		return nil
	}
	links, _ := s.messages.(store.StarsInvoiceLinks)
	return links
}
