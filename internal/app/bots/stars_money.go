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

// StarsSubscriptions exposes the Stars subscription store (wave3-money) when
// the message store provides it, or nil.
func (s *Service) StarsSubscriptions() store.StarsSubscriptions {
	if s == nil {
		return nil
	}
	subs, _ := s.messages.(store.StarsSubscriptions)
	return subs
}
