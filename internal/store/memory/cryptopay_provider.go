package memory

import (
	"context"
	"sort"
	"strings"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Hosted payment provider path (store.CryptoPayProviderStore), kept on the
// same CryptoPayStore and lock as the invoices.

var _ store.CryptoPayProviderStore = (*CryptoPayStore)(nil)

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	return append([]byte(nil), b...)
}

func cloneProviderSettings(o domain.CryptoPayProviderSettings) domain.CryptoPayProviderSettings {
	o.NowPaymentsAPIKeySealed = cloneBytes(o.NowPaymentsAPIKeySealed)
	o.NowPaymentsIPNSecretSealed = cloneBytes(o.NowPaymentsIPNSecretSealed)
	return o
}

func (s *CryptoPayStore) GetProviderSettings(context.Context) (domain.CryptoPayProviderSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneProviderSettings(s.providerSettings), nil
}

func (s *CryptoPayStore) SaveProviderSettings(_ context.Context, o domain.CryptoPayProviderSettings, expectedVersion int64) (domain.CryptoPayProviderSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.providerSettings.Version != expectedVersion {
		return domain.CryptoPayProviderSettings{}, domain.ErrCryptoPaySettingsConflict
	}
	o = cloneProviderSettings(o)
	o.Version = expectedVersion + 1
	if o.UpdatedAt.IsZero() {
		o.UpdatedAt = time.Now()
	}
	s.providerSettings = o
	return cloneProviderSettings(o), nil
}

func (s *CryptoPayStore) SetInvoiceProvider(_ context.Context, invoiceID int64, providerInvoiceID, providerURL string) (domain.CryptoInvoice, error) {
	if providerInvoiceID == "" {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[invoiceID]
	if inv == nil {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if inv.Provider == "" || (inv.ProviderInvoiceID != "" && inv.ProviderInvoiceID != providerInvoiceID) {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	for _, other := range s.invoices {
		if other.ID != inv.ID && other.Provider == inv.Provider && other.ProviderInvoiceID == providerInvoiceID {
			return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
		}
	}
	inv.ProviderInvoiceID, inv.ProviderURL = providerInvoiceID, providerURL
	return *inv, nil
}

func (s *CryptoPayStore) UpsertProviderPayment(_ context.Context, p domain.CryptoProviderPayment) (domain.CryptoProviderPayment, error) {
	if p.Provider == "" || p.PaymentID == "" || p.InvoiceID <= 0 || p.Status == "" {
		return domain.CryptoProviderPayment{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.invoices[p.InvoiceID] == nil {
		return domain.CryptoProviderPayment{}, domain.ErrCryptoInvoiceNotFound
	}
	if s.providerPayments == nil {
		s.providerPayments = map[[2]string]*domain.CryptoProviderPayment{}
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = p.CreatedAt
	}
	k := [2]string{p.Provider, p.PaymentID}
	if cur := s.providerPayments[k]; cur != nil {
		if cur.InvoiceID != p.InvoiceID {
			return domain.CryptoProviderPayment{}, domain.ErrCryptoProviderPaymentConflict
		}
		p.CreatedAt = cur.CreatedAt
		p.Verified = p.Verified || (cur.Verified && cur.Status == p.Status && cur.ParentPaymentID == p.ParentPaymentID &&
			cur.PriceAmount == p.PriceAmount && cur.PriceCurrency == p.PriceCurrency)
		if cur.Status == p.Status && cur.ActuallyPaid == p.ActuallyPaid {
			p.UpdatedAt = cur.UpdatedAt
		}
		p.Resolution, p.ResolvedBy, p.ResolvedAt = cur.Resolution, cur.ResolvedBy, cur.ResolvedAt
		p.StarsCredited, p.Note = cur.StarsCredited, cur.Note
		if p.CheckedAt.IsZero() {
			p.CheckedAt = cur.CheckedAt
		}
	}
	cp := p
	s.providerPayments[k] = &cp
	return p, nil
}

func (s *CryptoPayStore) ListProviderPayments(_ context.Context, invoiceID int64) ([]domain.CryptoProviderPayment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.CryptoProviderPayment
	for _, p := range s.providerPayments {
		if p.InvoiceID == invoiceID {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].PaymentID < out[j].PaymentID
	})
	return out, nil
}

func (s *CryptoPayStore) UpdateProviderInvoiceState(_ context.Context, st domain.CryptoProviderInvoiceState) (domain.CryptoInvoice, error) {
	if !st.Status.Valid() || st.UpdatedAt.IsZero() {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[st.InvoiceID]
	if inv == nil || inv.Provider == "" {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if !inv.Status.Credited() {
		inv.Status = st.Status
	}
	inv.ProviderPaymentID, inv.ProviderStatus = st.ProviderPaymentID, st.ProviderStatus
	inv.PayCurrency, inv.ActuallyPaid = st.PayCurrency, st.ActuallyPaid
	inv.OutcomeAmount, inv.OutcomeCurrency = st.OutcomeAmount, st.OutcomeCurrency
	inv.UpdatedAt = st.UpdatedAt
	return *inv, nil
}

func (s *CryptoPayStore) ListProviderInvoicesToPoll(_ context.Context, provider string, since time.Time, limit int) ([]domain.CryptoInvoice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.CryptoInvoice
	for _, inv := range s.invoices {
		if inv.Provider != provider || !inv.CreatedAt.After(since) {
			continue
		}
		pending := !inv.Status.Credited()
		for _, p := range s.providerPayments {
			if p.InvoiceID == inv.ID && !(p.Verified && providerFinal(p.Status)) {
				pending = true
			}
		}
		if pending {
			out = append(out, *inv)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func providerFinal(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "finished", "failed", "refunded", "expired":
		return true
	}
	return false
}

func (s *CryptoPayStore) SettleProviderPayment(ctx context.Context, req domain.CryptoProviderPaymentSettle) (domain.CryptoProviderPaymentSettleResult, error) {
	if req.Provider == "" || req.PaymentID == "" || req.InvoiceID <= 0 || req.Actor == "" || req.Date.IsZero() {
		return domain.CryptoProviderPaymentSettleResult{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[req.InvoiceID]
	p := s.providerPayments[[2]string{req.Provider, req.PaymentID}]
	if inv == nil || p == nil || p.InvoiceID != inv.ID {
		return domain.CryptoProviderPaymentSettleResult{}, domain.ErrCryptoInvoiceNotFound
	}
	out := domain.CryptoProviderPaymentSettleResult{Invoice: *inv, Payment: *p}
	if p.Resolution != "" {
		return out, nil
	}
	resolution, stars := domain.CryptoExtraPaymentResolved, int64(0)
	if req.Credit {
		if inv.UserID <= 0 {
			return domain.CryptoProviderPaymentSettleResult{}, domain.ErrCryptoInvoiceOwnerGone
		}
		if s.stars == nil {
			return domain.CryptoProviderPaymentSettleResult{}, domain.ErrCryptoInvoiceInvalid
		}
		target, from := inv.UserID, domain.Peer{}
		if inv.RecipientUserID > 0 && inv.RecipientUserID != inv.UserID {
			target, from = inv.RecipientUserID, domain.Peer{Type: domain.PeerTypeUser, ID: inv.UserID}
		}
		bal, err := s.stars.Credit(ctx, target, inv.Stars, domain.StarsReasonCryptoPurchase, from, int(req.Date.Unix()), req.Title, req.Description)
		if err != nil {
			return domain.CryptoProviderPaymentSettleResult{}, err
		}
		out.Balance, out.Credited = bal, true
		resolution, stars = domain.CryptoExtraPaymentCredited, inv.Stars
	}
	p.Resolution, p.ResolvedBy, p.ResolvedAt, p.StarsCredited, p.Note = resolution, req.Actor, req.Date, stars, req.Note
	out.Payment, out.Settled = *p, true
	return out, nil
}

func (s *CryptoPayStore) ListOpenExtraProviderPayments(_ context.Context, provider string, limit int) ([]domain.CryptoProviderPayment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.CryptoProviderPayment
	for _, p := range s.providerPayments {
		inv := s.invoices[p.InvoiceID]
		if p.Provider == provider && inv != nil && domain.CryptoProviderPaymentIsExtra(*inv, *p) {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].PaymentID < out[j].PaymentID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
