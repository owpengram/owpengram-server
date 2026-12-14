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
	override domain.CryptoPaySettingsOverride
	nextInv  int64
	nextPay  int64

	hot       *domain.CryptoHotWallet
	checkouts map[string]*domain.CryptoCheckout
	sweeps    []domain.CryptoSweep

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
		payments: map[int64][]domain.CryptoPayment{},
		credits:  map[int64]bool{},
		cursors:  map[string][]byte{},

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
	if o.Enabled != nil {
		v := *o.Enabled
		out.Enabled = &v
	}
	out.Chains = cloneStringPtr(o.Chains)
	out.RPCURL, out.Confirmations = cloneStringPtr(o.RPCURL), cloneStringPtr(o.Confirmations)
	out.ExplorerURL, out.Tokens = cloneStringPtr(o.ExplorerURL), cloneStringPtr(o.Tokens)
	out.Packages, out.Rates = cloneStringPtr(o.Packages), cloneStringPtr(o.Rates)
	out.InvoiceTTL, out.PollInterval, out.LateWindow = cloneStringPtr(o.InvoiceTTL), cloneStringPtr(o.PollInterval), cloneStringPtr(o.LateWindow)
	out.AutoSweepTo, out.AutoSweepMin = cloneStringPtr(o.AutoSweepTo), cloneStringPtr(o.AutoSweepMin)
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

func (s *CryptoPayStore) ListDepositAddresses(_ context.Context, limit int) ([]domain.CryptoDepositAddress, error) {
	if limit <= 0 {
		limit = 1000
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	type key struct {
		chain, keyID string
		index        int64
	}
	groups := map[key]*domain.CryptoDepositAddress{}
	for _, inv := range s.invoices {
		if inv.Provider != "" {
			continue
		}
		k := key{inv.Chain, inv.KeyID, inv.DerivationIndex}
		g := groups[k]
		if g == nil {
			g = &domain.CryptoDepositAddress{Chain: inv.Chain, KeyID: inv.KeyID, DerivationIndex: inv.DerivationIndex, Address: inv.Address,
				AddressURLTemplate: inv.AddressURLTemplate, FirstInvoiceAt: inv.CreatedAt, LastInvoiceAt: inv.CreatedAt}
			groups[k] = g
		}
		g.Invoices++
		switch inv.Status {
		case domain.CryptoInvoicePending, domain.CryptoInvoiceSeen, domain.CryptoInvoiceUnderpaid:
			g.OpenInvoices++
		}
		if inv.CreatedAt.Before(g.FirstInvoiceAt) {
			g.FirstInvoiceAt = inv.CreatedAt
		}
		if inv.CreatedAt.After(g.LastInvoiceAt) {
			g.LastInvoiceAt = inv.CreatedAt
		}
	}
	out := make([]domain.CryptoDepositAddress, 0, len(groups))
	for _, g := range groups {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Chain != b.Chain {
			return a.Chain < b.Chain
		}
		if a.KeyID != b.KeyID {
			return a.KeyID < b.KeyID
		}
		return a.DerivationIndex < b.DerivationIndex
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *CryptoPayStore) ListPendingPayments(_ context.Context, limit int) ([]domain.CryptoPendingPayment, error) {
	if limit <= 0 {
		limit = 200
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.CryptoPendingPayment
	for id, ps := range s.payments {
		inv := s.invoices[id]
		if inv == nil {
			continue
		}
		for _, p := range ps {
			if p.Status != domain.CryptoPaymentSeen {
				continue
			}
			out = append(out, domain.CryptoPendingPayment{
				InvoiceID: inv.ID, Chain: inv.Chain, Asset: inv.Asset, Decimals: inv.Decimals, Address: inv.Address,
				TxHash: p.TxHash, AmountRaw: normRaw(p.AmountRaw), Confirmations: p.Confirmations, Required: inv.Confirmations,
				InvoiceStatus: inv.Status, TxURLTemplate: inv.TxURLTemplate, FirstSeenAt: p.FirstSeenAt,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FirstSeenAt.After(out[j].FirstSeenAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *CryptoPayStore) CountOpenInvoicesByKey(_ context.Context, now time.Time) ([]domain.CryptoOpenInvoices, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[[2]string]int64{}
	for _, inv := range s.invoices {
		if inv.Provider != "" {
			continue
		}
		open := inv.Status == domain.CryptoInvoiceSeen ||
			((inv.Status == domain.CryptoInvoicePending || inv.Status == domain.CryptoInvoiceUnderpaid) && inv.ExpiresAt.After(now))
		if open {
			counts[[2]string{inv.Chain, inv.KeyID}]++
		}
	}
	out := make([]domain.CryptoOpenInvoices, 0, len(counts))
	for k, n := range counts {
		out = append(out, domain.CryptoOpenInvoices{Chain: k[0], KeyID: k[1], Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Chain != out[j].Chain {
			return out[i].Chain < out[j].Chain
		}
		return out[i].KeyID < out[j].KeyID
	})
	return out, nil
}

func (s *CryptoPayStore) GetHotWallet(context.Context) (domain.CryptoHotWallet, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hot == nil {
		return domain.CryptoHotWallet{}, false, nil
	}
	out := *s.hot
	out.SealedSeed = append([]byte(nil), s.hot.SealedSeed...)
	return out, true, nil
}

func (s *CryptoPayStore) CreateHotWallet(_ context.Context, w domain.CryptoHotWallet) (domain.CryptoHotWallet, error) {
	if w.KeyID == "" || w.XPub == "" || len(w.SealedSeed) == 0 || w.KeyCheck == "" {
		return domain.CryptoHotWallet{}, domain.ErrCryptoInvoiceInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hot != nil {
		return domain.CryptoHotWallet{}, domain.ErrCryptoHotWalletExists
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = time.Now()
	}
	w.SealedSeed = append([]byte(nil), w.SealedSeed...)
	s.hot = &w
	out := w
	out.SealedSeed = append([]byte(nil), w.SealedSeed...)
	return out, nil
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

func (s *CryptoPayStore) RecordSweep(_ context.Context, sw domain.CryptoSweep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sw.ID = int64(len(s.sweeps) + 1)
	s.sweeps = append(s.sweeps, sw)
	return nil
}

func (s *CryptoPayStore) ListSweeps(_ context.Context, limit int) ([]domain.CryptoSweep, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.CryptoSweep, 0, len(s.sweeps))
	for i := len(s.sweeps) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		out = append(out, s.sweeps[i])
	}
	return out, nil
}
