package cryptopay

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
)

// Run is the shared watcher: one pass per chain every poll interval, with
// exponential backoff per chain on errors. It returns when ctx ends. While
// the feature is disabled it idles; Reconfigure (admin panel settings)
// restarts the loop with the new configuration in place.
func (s *Service) Run(ctx context.Context) {
	if s == nil {
		return
	}
	s.running.Store(true)
	defer s.running.Store(false)
	go s.dispatchLoop(ctx)
	go s.npLoop(ctx)
	go s.npMinimumLoop(ctx)
	for {
		st := s.state()
		if !st.settings.Enabled {
			select {
			case <-ctx.Done():
				return
			case <-s.reload:
				continue
			}
		}
		for _, key := range st.order {
			c := st.chains[key].cfg
			s.log.Info("cryptopay: watching chain", zap.String("chain", c.Key), zap.String("name", c.Name),
				zap.Bool("testnet", c.Testnet), zap.Int("confirmations", c.Confirmations), zap.Int("coins", len(c.Assets())),
				zap.String("key_path", st.settings.KeyPath), zap.String("key_id", st.settings.KeyID))
		}
		if !s.watch(ctx, st) {
			return
		}
		s.log.Info("cryptopay: settings changed, watcher restarting")
	}
}

// watch runs st until ctx ends (false) or the configuration changes (true).
func (s *Service) watch(ctx context.Context, st *runtimeState) bool {
	ticker := time.NewTicker(st.settings.PollInterval)
	defer ticker.Stop()
	for {
		s.tick(ctx, st)
		select {
		case <-ctx.Done():
			return false
		case <-s.reload:
			return true
		case <-ticker.C:
		}
	}
}

func (s *Service) dispatchLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-s.events:
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			s.dispatch(dctx, []event{e})
			cancel()
		}
	}
}

func (s *Service) tick(ctx context.Context, st *runtimeState) {
	now := s.now()
	for _, key := range st.order {
		ch := st.chains[key]
		ch.mu.Lock()
		wait := now.Before(ch.nextAttempt)
		ch.mu.Unlock()
		if wait {
			continue
		}
		err := s.syncChain(ctx, st, ch)
		ch.mu.Lock()
		if err != nil && ctx.Err() == nil {
			if ch.backoff == 0 {
				ch.backoff = st.settings.PollInterval
			} else {
				ch.backoff *= 2
			}
			if ch.backoff > maxBackoff {
				ch.backoff = maxBackoff
			}
			ch.nextAttempt = s.now().Add(ch.backoff)
			s.log.Warn("cryptopay: chain sync failed, backing off", zap.String("chain", key),
				zap.Duration("retry_in", ch.backoff), zap.Error(err))
		} else if err == nil {
			ch.backoff, ch.nextAttempt = 0, time.Time{}
		}
		ch.mu.Unlock()
	}
}

// SyncOnce runs one pass over every chain (tests, admin tooling).
func (s *Service) SyncOnce(ctx context.Context) error {
	if !s.hotEnabled() {
		return ErrDisabled
	}
	st := s.state()
	var errs []error
	for _, key := range st.order {
		if err := s.syncChain(ctx, st, st.chains[key]); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// chainLock is the per-chain-key lock every watcher pass holds.
func (s *Service) chainLock(key string) *sync.Mutex {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	l := s.syncLocks[key]
	if l == nil {
		l = &sync.Mutex{}
		s.syncLocks[key] = l
	}
	return l
}

// syncChain is one watcher pass over one chain: expire, scan, re-check,
// reconcile, credit. Every step is persisted before the cursor moves, so a
// crash at any point only repeats work (payments are deduplicated, credits
// are idempotent).
func (s *Service) syncChain(ctx context.Context, st *runtimeState, ch *chainRuntime) error {
	lock := s.chainLock(ch.cfg.Key)
	lock.Lock()
	defer lock.Unlock()
	now := s.now()
	key := ch.cfg.Key
	invoices, err := s.store.ListWatchedInvoices(ctx, key, now.Add(-st.settings.LateWindow), maxWatchedPerChain)
	if err != nil {
		return err
	}
	cursor, err := s.store.GetCursor(ctx, key)
	if err != nil {
		return err
	}
	watches := make([]Watch, 0, len(invoices))
	byAddr := make(map[string]int, len(invoices)) // normalized address + asset -> index
	for i, inv := range invoices {
		a := invoiceAsset(inv)
		watches = append(watches, Watch{InvoiceID: inv.ID, Address: inv.Address, Asset: a, FromHeight: inv.StartHeight, Fresh: inv.ScannedHeight == 0})
		byAddr[ch.driver.NormalizeAddress(inv.Address)+"|"+a.Key()] = i
	}
	res, err := ch.driver.Scan(ctx, cursor, watches)
	if err != nil {
		return err
	}
	var events []event
	if len(invoices) == 0 {
		if err := s.store.SetCursor(ctx, key, res.Cursor); err != nil {
			return err
		}
		ch.setLastSync(s.now())
		return nil
	}

	ids := make([]int64, len(invoices))
	for i, inv := range invoices {
		ids[i] = inv.ID
	}
	known, err := s.store.ListPayments(ctx, ids)
	if err != nil {
		return err
	}
	settled := map[string]bool{} // invoice|tx|index of confirmed or failed payments
	for id, list := range known {
		for _, p := range list {
			if p.Status == domain.CryptoPaymentConfirmed || p.Status == domain.CryptoPaymentFailed {
				settled[fmt.Sprintf("%d|%s|%d", id, p.TxHash, p.TxIndex)] = true
			}
		}
	}

	// A scanned transfer is only ever recorded as "seen": it reaches
	// "confirmed" through the Check below (receipt status + depth), so a
	// reverted transaction found deep in a catch-up scan is never counted.
	// Settled payments are not touched again by a re-scan.
	touched := map[int64]bool{}
	for _, t := range res.Transfers {
		i, ok := byAddr[ch.driver.NormalizeAddress(t.Address)+"|"+t.Asset.Key()]
		if !ok || t.Amount == nil || t.Amount.Sign() <= 0 {
			continue
		}
		inv := invoices[i]
		if settled[fmt.Sprintf("%d|%s|%d", inv.ID, t.TxHash, t.TxIndex)] {
			continue
		}
		if _, err := s.store.UpsertPayment(ctx, domain.CryptoPayment{
			InvoiceID: inv.ID, TxHash: t.TxHash, TxIndex: t.TxIndex, LogIndex: t.LogIndex,
			AmountRaw: t.Amount.String(), Height: t.Height, BlockHash: t.BlockHash,
			Confirmations: confirmationsAt(res.Head, t.Height), Status: domain.CryptoPaymentSeen,
			FirstSeenAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		touched[inv.ID] = true
	}

	payments, err := s.store.ListPayments(ctx, ids)
	if err != nil {
		return err
	}
	// Re-check every payment that is not settled yet: its depth grows, a
	// reorg may drop it (or bring a dropped one back), it may have failed.
	type pending struct {
		inv domain.CryptoInvoice
		p   domain.CryptoPayment
	}
	var refs []TransferRef
	var owners []pending
	for _, inv := range invoices {
		for _, p := range payments[inv.ID] {
			if p.Status == domain.CryptoPaymentSeen || p.Status == domain.CryptoPaymentDropped {
				refs = append(refs, TransferRef{TxHash: p.TxHash, TxIndex: p.TxIndex, Address: inv.Address, Asset: invoiceAsset(inv)})
				owners = append(owners, pending{inv: inv, p: p})
			}
		}
	}
	if len(refs) > 0 {
		states, err := ch.driver.Check(ctx, res.Head, refs)
		if err != nil {
			return err
		}
		for i, st := range states {
			if i >= len(owners) {
				break
			}
			o := owners[i]
			next := o.p
			switch {
			case !st.Found:
				next.Status, next.Confirmations = domain.CryptoPaymentDropped, 0
			case st.Failed:
				next.Status = domain.CryptoPaymentFailed
			default:
				next.Height, next.BlockHash, next.Confirmations = st.Height, st.BlockHash, st.Confirmations
				if st.Amount != nil && st.Amount.Sign() > 0 {
					next.AmountRaw = st.Amount.String()
				}
				next.Status = domain.CryptoPaymentSeen
				if next.Confirmations >= int64(o.inv.Confirmations) {
					next.Status = domain.CryptoPaymentConfirmed
				}
			}
			if next.Status == o.p.Status && next.Confirmations == o.p.Confirmations && next.Height == o.p.Height &&
				next.BlockHash == o.p.BlockHash && next.AmountRaw == o.p.AmountRaw {
				continue
			}
			if next.Status == domain.CryptoPaymentDropped && o.p.Status != domain.CryptoPaymentDropped {
				s.log.Warn("cryptopay: payment left the chain (reorg)", zap.String("chain", key),
					zap.Int64("invoice_id", o.inv.ID), zap.String("tx", o.p.TxHash))
			}
			next.UpdatedAt = now
			if _, err := s.store.UpsertPayment(ctx, next); err != nil {
				return err
			}
			touched[o.inv.ID] = true
		}
		if payments, err = s.store.ListPayments(ctx, ids); err != nil {
			return err
		}
	}

	if err := s.store.SetCursor(ctx, key, res.Cursor); err != nil {
		return err
	}
	if res.ScannedTo > 0 {
		if err := s.store.MarkScanned(ctx, ids, res.ScannedTo); err != nil {
			return err
		}
	}
	for _, inv := range invoices {
		ev, err := s.reconcile(ctx, inv, payments[inv.ID], now, touched[inv.ID])
		if err != nil {
			s.log.Error("cryptopay: reconcile invoice", zap.Int64("invoice_id", inv.ID), zap.Error(err))
			continue
		}
		events = append(events, ev...)
	}
	ch.setLastSync(s.now())
	s.emit(ctx, events)
	return nil
}

func (ch *chainRuntime) setLastSync(t time.Time) {
	ch.mu.Lock()
	ch.lastSync = t
	ch.mu.Unlock()
}

func confirmationsAt(head, height int64) int64 {
	if height <= 0 {
		return 0
	}
	if head < height {
		return 1
	}
	return head - height + 1
}

type paymentSums struct {
	received  *big.Int // seen + confirmed
	confirmed *big.Int
	lastTx    string // the most recently first-seen counted payment
	lastSeen  time.Time
}

func sumPayments(ps []domain.CryptoPayment) paymentSums {
	out := paymentSums{received: new(big.Int), confirmed: new(big.Int)}
	for _, p := range ps {
		if p.Status != domain.CryptoPaymentSeen && p.Status != domain.CryptoPaymentConfirmed {
			continue
		}
		amt := ParseRaw(p.AmountRaw)
		out.received.Add(out.received, amt)
		if p.Status == domain.CryptoPaymentConfirmed {
			out.confirmed.Add(out.confirmed, amt)
			if !p.FirstSeenAt.Before(out.lastSeen) {
				out.lastSeen, out.lastTx = p.FirstSeenAt, p.TxHash
			}
		}
	}
	return out
}

// Evaluate is the invoice state machine for an invoice that is not yet
// credited: what status the received/confirmed amounts mean at now.
func Evaluate(amount, received, confirmed *big.Int, expiresAt, now time.Time) domain.CryptoInvoiceStatus {
	expired := !now.Before(expiresAt)
	switch {
	case confirmed.Cmp(amount) >= 0:
		return domain.CryptoInvoicePaid
	case received.Cmp(amount) >= 0:
		return domain.CryptoInvoiceSeen
	case expired:
		return domain.CryptoInvoiceExpired
	case received.Sign() > 0:
		return domain.CryptoInvoiceUnderpaid
	default:
		return domain.CryptoInvoicePending
	}
}

// reconcile moves one invoice to the state its payments imply, crediting it
// once it is paid in full.
func (s *Service) reconcile(ctx context.Context, inv domain.CryptoInvoice, payments []domain.CryptoPayment, now time.Time, touched bool) ([]event, error) {
	amount := ParseRaw(inv.AmountRaw)
	sum := sumPayments(payments)
	surplus := new(big.Int).Sub(sum.confirmed, amount)
	if surplus.Sign() < 0 {
		surplus.SetInt64(0)
	}
	progress := domain.CryptoInvoiceProgress{
		InvoiceID:    inv.ID,
		ReceivedRaw:  sum.received.String(),
		ConfirmedRaw: sum.confirmed.String(),
		SurplusRaw:   surplus.String(),
		PaidAt:       inv.PaidAt,
		UpdatedAt:    now,
	}

	if inv.Status.Credited() {
		// Already credited: only a later extra payment can change anything,
		// and it can only ever become surplus.
		progress.Status = domain.CryptoInvoiceCredited
		if surplus.Cmp(ParseRaw(inv.SurplusResolvedRaw)) > 0 {
			progress.Status = domain.CryptoInvoiceOverpaid
		}
		if progress.Status == inv.Status && progress.ReceivedRaw == ParseRaw(inv.ReceivedRaw).String() &&
			progress.ConfirmedRaw == ParseRaw(inv.ConfirmedRaw).String() && progress.SurplusRaw == ParseRaw(inv.SurplusRaw).String() {
			return nil, nil
		}
		updated, err := s.store.UpdateInvoiceProgress(ctx, progress)
		if err != nil {
			return nil, err
		}
		if updated.Status == domain.CryptoInvoiceOverpaid && inv.Status != domain.CryptoInvoiceOverpaid {
			s.log.Warn("cryptopay: extra payment after credit recorded as surplus", zap.Int64("invoice_id", inv.ID),
				zap.String("surplus_raw", updated.SurplusRaw), zap.String("asset", inv.Asset))
		}
		return []event{{inv: updated}}, nil
	}

	status := Evaluate(amount, sum.received, sum.confirmed, inv.ExpiresAt, now)
	if status == domain.CryptoInvoicePaid && inv.UserID > 0 {
		late := !sum.lastSeen.IsZero() && sum.lastSeen.After(inv.ExpiresAt)
		final := domain.CryptoInvoiceCredited
		if surplus.Sign() > 0 {
			final = domain.CryptoInvoiceOverpaid
		}
		res, err := s.store.CreditInvoice(ctx, domain.CryptoCreditRequest{
			InvoiceID:    inv.ID,
			TxHash:       sum.lastTx,
			Actor:        CreditActorWatcher,
			Status:       final,
			ReceivedRaw:  sum.received.String(),
			ConfirmedRaw: sum.confirmed.String(),
			SurplusRaw:   surplus.String(),
			Late:         late,
			Title:        "Crypto purchase",
			Description:  creditDescription(inv, sum.lastTx),
			Date:         now,
		})
		if errors.Is(err, domain.ErrCryptoInvoiceOwnerGone) {
			status = domain.CryptoInvoicePaid
		} else if err != nil {
			return nil, err
		} else {
			if res.Credited {
				fields := []zap.Field{zap.Int64("invoice_id", inv.ID), zap.Int64("user_id", inv.UserID),
					zap.Int64("stars", inv.Stars), zap.String("tx", sum.lastTx), zap.String("status", string(final))}
				if late {
					s.log.Warn("cryptopay: late payment credited after the invoice expired", fields...)
				} else {
					s.log.Info("cryptopay: invoice credited", fields...)
				}
				if final == domain.CryptoInvoiceOverpaid {
					s.log.Warn("cryptopay: invoice overpaid, surplus recorded for manual handling", zap.Int64("invoice_id", inv.ID),
						zap.String("surplus_raw", surplus.String()), zap.String("asset", inv.Asset))
				}
				return []event{{inv: res.Invoice, credited: true}}, nil
			}
			return nil, nil
		}
	}
	if status == domain.CryptoInvoicePaid && inv.PaidAt.IsZero() {
		progress.PaidAt = now
		s.log.Warn("cryptopay: invoice paid but its account was deleted; handle manually", zap.Int64("invoice_id", inv.ID))
	}
	progress.Status = status
	changed := status != inv.Status || progress.ReceivedRaw != ParseRaw(inv.ReceivedRaw).String() ||
		progress.ConfirmedRaw != ParseRaw(inv.ConfirmedRaw).String() || !progress.PaidAt.Equal(inv.PaidAt)
	if !changed && !touched {
		return nil, nil
	}
	updated := inv
	if changed {
		var err error
		if updated, err = s.store.UpdateInvoiceProgress(ctx, progress); err != nil {
			return nil, err
		}
		if status == domain.CryptoInvoiceExpired && inv.Status != domain.CryptoInvoiceExpired {
			s.log.Info("cryptopay: invoice expired", zap.Int64("invoice_id", inv.ID), zap.String("received_raw", progress.ReceivedRaw))
		}
	}
	if updated.UserID <= 0 {
		return nil, nil
	}
	return []event{{inv: updated}}, nil
}
