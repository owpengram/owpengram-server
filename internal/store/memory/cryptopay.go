package memory

import (
	"context"
	"math/big"
	"sort"
	"sync"
	"time"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// CryptoPayStore is the in-memory store.CryptoPayStore. Crediting goes
// through the given Stars ledger, under this store's lock, so a credit and
// the invoice's credited mark happen together (as in the postgres store).
type CryptoPayStore struct {
	mu       sync.Mutex
	stars    store.StarsStore
	indexes  map[string]int64
	invoices map[int64]*domain.CryptoInvoice
	payments map[int64][]domain.CryptoPayment
	credits  map[int64]bool
	cursors  map[string][]byte
	nextInv  int64
	nextPay  int64
}

var _ store.CryptoPayStore = (*CryptoPayStore)(nil)

// NewCryptoPayStore returns an empty store crediting through stars.
func NewCryptoPayStore(stars store.StarsStore) *CryptoPayStore {
	return &CryptoPayStore{
		stars:    stars,
		indexes:  map[string]int64{},
		invoices: map[int64]*domain.CryptoInvoice{},
		payments: map[int64][]domain.CryptoPayment{},
		credits:  map[int64]bool{},
		cursors:  map[string][]byte{},
	}
}

func (s *CryptoPayStore) AllocateDerivationIndex(_ context.Context, keyID string) (int64, error) {
	if keyID == "" {
		return 0, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexes[keyID]
	s.indexes[keyID] = i + 1
	return i, nil
}

func normRaw(v string) string {
	n, ok := new(big.Int).SetString(v, 10)
	if !ok {
		return "0"
	}
	return n.String()
}

func (s *CryptoPayStore) CreateInvoice(_ context.Context, inv domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	if inv.UserID <= 0 || inv.Address == "" || inv.Stars <= 0 || inv.KeyID == "" || !inv.Status.Valid() {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.invoices {
		if other.KeyID == inv.KeyID && other.DerivationIndex == inv.DerivationIndex {
			return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
		}
	}
	s.nextInv++
	inv.ID = s.nextInv
	inv.AmountRaw = normRaw(inv.AmountRaw)
	inv.ReceivedRaw, inv.ConfirmedRaw = normRaw(inv.ReceivedRaw), normRaw(inv.ConfirmedRaw)
	inv.SurplusRaw, inv.SurplusResolvedRaw = normRaw(inv.SurplusRaw), normRaw(inv.SurplusResolvedRaw)
	cp := inv
	s.invoices[inv.ID] = &cp
	return inv, nil
}

func (s *CryptoPayStore) GetInvoice(_ context.Context, id int64) (domain.CryptoInvoice, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[id]
	if inv == nil {
		return domain.CryptoInvoice{}, false, nil
	}
	return *inv, true, nil
}

func (s *CryptoPayStore) CountOpenInvoices(_ context.Context, userID int64, expiresAfter time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, inv := range s.invoices {
		if inv.UserID == userID && inv.Open() && inv.ExpiresAt.After(expiresAfter) {
			n++
		}
	}
	return n, nil
}

func (s *CryptoPayStore) ListWatchedInvoices(_ context.Context, chain string, lateSince time.Time, limit int) ([]domain.CryptoInvoice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.CryptoInvoice
	for _, inv := range s.invoices {
		if inv.Chain != chain || !watched(*inv, lateSince) {
			continue
		}
		out = append(out, *inv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func watched(inv domain.CryptoInvoice, lateSince time.Time) bool {
	recent := inv.ExpiresAt.After(lateSince)
	switch inv.Status {
	case domain.CryptoInvoicePending, domain.CryptoInvoiceSeen, domain.CryptoInvoiceUnderpaid:
		return true
	case domain.CryptoInvoicePaid:
		return inv.UserID > 0 || recent
	case domain.CryptoInvoiceExpired, domain.CryptoInvoiceCredited, domain.CryptoInvoiceOverpaid:
		return recent
	}
	return false
}

func (s *CryptoPayStore) ListPayments(_ context.Context, invoiceIDs []int64) (map[int64][]domain.CryptoPayment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[int64][]domain.CryptoPayment, len(invoiceIDs))
	for _, id := range invoiceIDs {
		if ps := s.payments[id]; len(ps) > 0 {
			out[id] = append([]domain.CryptoPayment(nil), ps...)
		}
	}
	return out, nil
}

func (s *CryptoPayStore) UpsertPayment(_ context.Context, p domain.CryptoPayment) (domain.CryptoPayment, error) {
	if p.InvoiceID <= 0 || p.TxHash == "" {
		return domain.CryptoPayment{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.invoices[p.InvoiceID] == nil {
		return domain.CryptoPayment{}, domain.ErrCryptoInvoiceNotFound
	}
	p.AmountRaw = normRaw(p.AmountRaw)
	list := s.payments[p.InvoiceID]
	for i, old := range list {
		if old.TxHash == p.TxHash && old.TxIndex == p.TxIndex {
			p.ID, p.FirstSeenAt = old.ID, old.FirstSeenAt
			list[i] = p
			return p, nil
		}
	}
	s.nextPay++
	p.ID = s.nextPay
	s.payments[p.InvoiceID] = append(list, p)
	return p, nil
}

func (s *CryptoPayStore) UpdateInvoiceProgress(_ context.Context, p domain.CryptoInvoiceProgress) (domain.CryptoInvoice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[p.InvoiceID]
	if inv == nil {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	status := p.Status
	if inv.Status.Credited() && !status.Credited() {
		status = inv.Status
	}
	if !inv.Status.Credited() && status.Credited() {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid // credits go through CreditInvoice
	}
	inv.Status = status
	inv.ReceivedRaw, inv.ConfirmedRaw, inv.SurplusRaw = normRaw(p.ReceivedRaw), normRaw(p.ConfirmedRaw), normRaw(p.SurplusRaw)
	if inv.PaidAt.IsZero() && !p.PaidAt.IsZero() {
		inv.PaidAt = p.PaidAt
	}
	inv.UpdatedAt = p.UpdatedAt
	return *inv, nil
}

func (s *CryptoPayStore) MarkScanned(_ context.Context, invoiceIDs []int64, height int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range invoiceIDs {
		if inv := s.invoices[id]; inv != nil && height > inv.ScannedHeight {
			inv.ScannedHeight = height
		}
	}
	return nil
}

func (s *CryptoPayStore) SetInvoiceMessage(_ context.Context, invoiceID int64, messageID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[invoiceID]
	if inv == nil {
		return domain.ErrCryptoInvoiceNotFound
	}
	inv.BotMessageID = messageID
	return nil
}

func (s *CryptoPayStore) CreditInvoice(ctx context.Context, req domain.CryptoCreditRequest) (domain.CryptoCreditResult, error) {
	if !req.Status.Credited() || req.Actor == "" {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[req.InvoiceID]
	if inv == nil {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceNotFound
	}
	if inv.Status.Credited() || s.credits[inv.ID] {
		return domain.CryptoCreditResult{Invoice: *inv}, nil
	}
	if inv.UserID <= 0 {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceOwnerGone
	}
	if s.stars == nil {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceInvalid
	}
	bal, err := s.stars.Credit(ctx, inv.UserID, inv.Stars, domain.StarsReasonCryptoPurchase, domain.Peer{}, int(req.Date.Unix()), req.Title, req.Description)
	if err != nil {
		return domain.CryptoCreditResult{}, err
	}
	s.credits[inv.ID] = true
	inv.Status = req.Status
	inv.ReceivedRaw, inv.ConfirmedRaw, inv.SurplusRaw = normRaw(req.ReceivedRaw), normRaw(req.ConfirmedRaw), normRaw(req.SurplusRaw)
	inv.Late = req.Late
	if inv.PaidAt.IsZero() {
		inv.PaidAt = req.Date
	}
	inv.CreditedAt = req.Date
	inv.StarsCredited = inv.Stars
	inv.CreditTxHash = req.TxHash
	inv.CreditedBy = req.Actor
	if req.Note != "" {
		inv.Note = req.Note
	}
	inv.UpdatedAt = req.Date
	return domain.CryptoCreditResult{Invoice: *inv, Balance: bal, Credited: true}, nil
}

func (s *CryptoPayStore) ResolveInvoice(_ context.Context, req domain.CryptoResolveRequest) (domain.CryptoInvoice, error) {
	if req.Actor == "" {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	inv := s.invoices[req.InvoiceID]
	if inv == nil {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if !inv.Status.Credited() {
		inv.CreditedAt = req.Date
		inv.CreditedBy = req.Actor
	}
	inv.Status = domain.CryptoInvoiceCredited
	inv.SurplusResolvedRaw = inv.SurplusRaw
	if req.Note != "" {
		inv.Note = req.Note
	}
	inv.UpdatedAt = req.Date
	return *inv, nil
}

func (s *CryptoPayStore) GetCursor(_ context.Context, chain string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.cursors[chain]...), nil
}

func (s *CryptoPayStore) SetCursor(_ context.Context, chain string, cursor []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[chain] = append([]byte(nil), cursor...)
	return nil
}

func (s *CryptoPayStore) AnonymizeUser(_ context.Context, userID int64, now time.Time) error {
	if userID <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, inv := range s.invoices {
		if inv.UserID != userID {
			continue
		}
		inv.UserID = 0
		inv.BotMessageID = 0
		switch inv.Status {
		case domain.CryptoInvoicePending, domain.CryptoInvoiceUnderpaid, domain.CryptoInvoiceSeen:
			inv.Status = domain.CryptoInvoiceExpired
		}
		inv.UpdatedAt = now
	}
	return nil
}
