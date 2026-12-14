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
	credits  map[int64]bool
	override domain.CryptoPaySettingsOverride
	nextInv  int64

	checkouts map[string]*domain.CryptoCheckout

	providerSettings domain.CryptoPayProviderSettings
	providerPayments map[[2]string]*domain.CryptoProviderPayment
}

var _ store.CryptoPayStore = (*CryptoPayStore)(nil)

// NewCryptoPayStore returns an empty store crediting through stars.
func NewCryptoPayStore(stars store.StarsStore) *CryptoPayStore {
	return &CryptoPayStore{
		stars:    stars,
		indexes:  map[string]int64{},
		invoices: map[int64]*domain.CryptoInvoice{},
		credits:  map[int64]bool{},

		checkouts: map[string]*domain.CryptoCheckout{},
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

// ListPayments: this store never records on-chain transfers (they belonged
// to the removed server wallet), so there are none.
func (s *CryptoPayStore) ListPayments(_ context.Context, invoiceIDs []int64) (map[int64][]domain.CryptoPayment, error) {
	return make(map[int64][]domain.CryptoPayment, len(invoiceIDs)), nil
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
	target, from := inv.UserID, domain.Peer{}
	if inv.RecipientUserID > 0 && inv.RecipientUserID != inv.UserID {
		target, from = inv.RecipientUserID, domain.Peer{Type: domain.PeerTypeUser, ID: inv.UserID}
	}
	bal, err := s.stars.Credit(ctx, target, inv.Stars, domain.StarsReasonCryptoPurchase, from, int(req.Date.Unix()), req.Title, req.Description)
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

func (s *CryptoPayStore) AnonymizeUser(_ context.Context, userID int64, now time.Time) error {
	if userID <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, c := range s.checkouts {
		if c.UserID == userID || c.RecipientUserID == userID {
			delete(s.checkouts, id)
		}
	}
	for _, inv := range s.invoices {
		if inv.RecipientUserID == userID {
			inv.RecipientUserID = 0
		}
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

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneOverride(o domain.CryptoPaySettingsOverride) domain.CryptoPaySettingsOverride {
	out := o
	out.Packages = cloneStringPtr(o.Packages)
	return out
}

func (s *CryptoPayStore) GetSettingsOverride(context.Context) (domain.CryptoPaySettingsOverride, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneOverride(s.override), nil
}

func (s *CryptoPayStore) SaveSettingsOverride(_ context.Context, o domain.CryptoPaySettingsOverride, expectedVersion int64) (domain.CryptoPaySettingsOverride, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.override.Version != expectedVersion {
		return domain.CryptoPaySettingsOverride{}, domain.ErrCryptoPaySettingsConflict
	}
	next := cloneOverride(o)
	next.Version = expectedVersion + 1
	if next.UpdatedAt.IsZero() {
		next.UpdatedAt = time.Now()
	}
	s.override = next
	return cloneOverride(next), nil
}

func (s *CryptoPayStore) CreateCheckout(_ context.Context, c domain.CryptoCheckout) error {
	if c.ID == "" || c.UserID <= 0 || c.Stars <= 0 || c.USDCents <= 0 {
		return domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.checkouts[c.ID]; ok {
		return domain.ErrCryptoInvoiceInvalid
	}
	s.checkouts[c.ID] = &c
	return nil
}

func (s *CryptoPayStore) GetCheckout(_ context.Context, id string) (domain.CryptoCheckout, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.checkouts[id]
	if c == nil {
		return domain.CryptoCheckout{}, false, nil
	}
	return *c, true, nil
}

func (s *CryptoPayStore) AttachCheckoutInvoice(_ context.Context, id string, invoiceID int64, expiresAt time.Time, maxInvoices int) (domain.CryptoCheckout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.checkouts[id]
	if c == nil {
		return domain.CryptoCheckout{}, domain.ErrCryptoCheckoutNotFound
	}
	if maxInvoices > 0 && c.Invoices >= maxInvoices {
		return domain.CryptoCheckout{}, domain.ErrCryptoInvoiceInvalid
	}
	c.InvoiceID = invoiceID
	c.Invoices++
	if expiresAt.After(c.ExpiresAt) {
		c.ExpiresAt = expiresAt
	}
	return *c, nil
}

func (s *CryptoPayStore) ListCheckoutInvoices(_ context.Context, checkoutID string) ([]domain.CryptoInvoice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.CryptoInvoice
	if checkoutID == "" {
		return out, nil
	}
	for _, inv := range s.invoices {
		if inv.CheckoutID == checkoutID {
			out = append(out, *inv)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
