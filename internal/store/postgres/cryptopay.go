package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
	"telesrv/internal/store/postgres/sqlcgen"
)

// CryptoPayStore persists the crypto payment receiver (migration
// 20261214600000_cryptopay). Crediting runs the Stars ledger's own Credit
// inside the same transaction that marks the invoice credited and writes the
// cryptopay_credits receipt, so a credit happens exactly once.
type CryptoPayStore struct {
	db sqlcgen.DBTX
}

// NewCryptoPayStore builds the store over a pool (or an open transaction).
func NewCryptoPayStore(db sqlcgen.DBTX) *CryptoPayStore {
	return &CryptoPayStore{db: db}
}

var _ store.CryptoPayStore = (*CryptoPayStore)(nil)

const cryptoInvoiceColumns = `id, user_id, chain, asset, asset_contract, decimals, key_id, derivation_index, address,
	stars, usd_cents, rate_usd, amount_raw::text, received_raw::text, confirmed_raw::text, surplus_raw::text,
	surplus_resolved_raw::text, confirmations, status, late, start_height, scanned_height, bot_message_id,
	tx_url_template, address_url_template, created_at, expires_at, paid_at, credited_at, stars_credited,
	credit_tx_hash, credited_by, note, updated_at`

func scanCryptoInvoice(row pgx.Row) (domain.CryptoInvoice, error) {
	var inv domain.CryptoInvoice
	var status string
	var paidAt, creditedAt *time.Time
	err := row.Scan(&inv.ID, &inv.UserID, &inv.Chain, &inv.Asset, &inv.AssetContract, &inv.Decimals, &inv.KeyID,
		&inv.DerivationIndex, &inv.Address, &inv.Stars, &inv.USDCents, &inv.RateUSD, &inv.AmountRaw, &inv.ReceivedRaw,
		&inv.ConfirmedRaw, &inv.SurplusRaw, &inv.SurplusResolvedRaw, &inv.Confirmations, &status, &inv.Late,
		&inv.StartHeight, &inv.ScannedHeight, &inv.BotMessageID, &inv.TxURLTemplate, &inv.AddressURLTemplate,
		&inv.CreatedAt, &inv.ExpiresAt, &paidAt, &creditedAt, &inv.StarsCredited, &inv.CreditTxHash, &inv.CreditedBy,
		&inv.Note, &inv.UpdatedAt)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	inv.Status = domain.CryptoInvoiceStatus(status)
	if paidAt != nil {
		inv.PaidAt = *paidAt
	}
	if creditedAt != nil {
		inv.CreditedAt = *creditedAt
	}
	return inv, nil
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func rawOrZero(v string) string {
	if v == "" {
		return "0"
	}
	return v
}

func (s *CryptoPayStore) AllocateDerivationIndex(ctx context.Context, keyID string) (int64, error) {
	if keyID == "" {
		return 0, domain.ErrCryptoInvoiceInvalid
	}
	var next int64
	err := s.db.QueryRow(ctx, `
INSERT INTO cryptopay_derivation_indexes (key_id, next_index, updated_at) VALUES ($1, 1, now())
ON CONFLICT (key_id) DO UPDATE SET next_index = cryptopay_derivation_indexes.next_index + 1, updated_at = now()
RETURNING next_index`, keyID).Scan(&next)
	if err != nil {
		return 0, fmt.Errorf("allocate cryptopay derivation index: %w", err)
	}
	return next - 1, nil
}

func (s *CryptoPayStore) CreateInvoice(ctx context.Context, inv domain.CryptoInvoice) (domain.CryptoInvoice, error) {
	if inv.UserID <= 0 || inv.Address == "" || inv.Stars <= 0 || inv.KeyID == "" || !inv.Status.Valid() {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	row := s.db.QueryRow(ctx, `
INSERT INTO cryptopay_invoices (user_id, chain, asset, asset_contract, decimals, key_id, derivation_index, address,
	stars, usd_cents, rate_usd, amount_raw, received_raw, confirmed_raw, surplus_raw, surplus_resolved_raw,
	confirmations, status, start_height, tx_url_template, address_url_template, created_at, expires_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::numeric,$13::numeric,$14::numeric,$15::numeric,$16::numeric,
	$17,$18,$19,$20,$21,$22,$23,$24)
RETURNING `+cryptoInvoiceColumns,
		inv.UserID, inv.Chain, inv.Asset, inv.AssetContract, inv.Decimals, inv.KeyID, inv.DerivationIndex, inv.Address,
		inv.Stars, inv.USDCents, inv.RateUSD, rawOrZero(inv.AmountRaw), rawOrZero(inv.ReceivedRaw), rawOrZero(inv.ConfirmedRaw),
		rawOrZero(inv.SurplusRaw), rawOrZero(inv.SurplusResolvedRaw), inv.Confirmations, string(inv.Status), inv.StartHeight,
		inv.TxURLTemplate, inv.AddressURLTemplate, inv.CreatedAt, inv.ExpiresAt, inv.UpdatedAt)
	out, err := scanCryptoInvoice(row)
	if err != nil {
		return domain.CryptoInvoice{}, fmt.Errorf("create cryptopay invoice: %w", err)
	}
	return out, nil
}

func (s *CryptoPayStore) GetInvoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error) {
	inv, err := scanCryptoInvoice(s.db.QueryRow(ctx, `SELECT `+cryptoInvoiceColumns+` FROM cryptopay_invoices WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoInvoice{}, false, nil
	}
	if err != nil {
		return domain.CryptoInvoice{}, false, fmt.Errorf("get cryptopay invoice: %w", err)
	}
	return inv, true, nil
}

func (s *CryptoPayStore) CountOpenInvoices(ctx context.Context, userID int64, expiresAfter time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(ctx, `
SELECT count(*) FROM cryptopay_invoices
WHERE user_id = $1 AND status IN ('pending','seen','underpaid','paid') AND expires_at > $2`, userID, expiresAfter).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count open cryptopay invoices: %w", err)
	}
	return n, nil
}

func (s *CryptoPayStore) ListWatchedInvoices(ctx context.Context, chain string, lateSince time.Time, limit int) ([]domain.CryptoInvoice, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.db.Query(ctx, `
SELECT `+cryptoInvoiceColumns+` FROM cryptopay_invoices
WHERE chain = $1 AND (
	status IN ('pending','seen','underpaid')
	OR (status = 'paid' AND (user_id <> 0 OR expires_at > $2))
	OR (status IN ('expired','credited','overpaid') AND expires_at > $2)
)
ORDER BY id
LIMIT $3`, chain, lateSince, limit)
	if err != nil {
		return nil, fmt.Errorf("list watched cryptopay invoices: %w", err)
	}
	defer rows.Close()
	var out []domain.CryptoInvoice
	for rows.Next() {
		inv, err := scanCryptoInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

const cryptoPaymentColumns = `id, invoice_id, tx_hash, tx_index, log_index, amount_raw::text, height, block_hash,
	confirmations, status, first_seen_at, updated_at`

func scanCryptoPayment(row pgx.Row) (domain.CryptoPayment, error) {
	var p domain.CryptoPayment
	var status string
	if err := row.Scan(&p.ID, &p.InvoiceID, &p.TxHash, &p.TxIndex, &p.LogIndex, &p.AmountRaw, &p.Height, &p.BlockHash,
		&p.Confirmations, &status, &p.FirstSeenAt, &p.UpdatedAt); err != nil {
		return domain.CryptoPayment{}, err
	}
	p.Status = domain.CryptoPaymentStatus(status)
	return p, nil
}

func (s *CryptoPayStore) ListPayments(ctx context.Context, invoiceIDs []int64) (map[int64][]domain.CryptoPayment, error) {
	out := make(map[int64][]domain.CryptoPayment, len(invoiceIDs))
	if len(invoiceIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT `+cryptoPaymentColumns+` FROM cryptopay_payments WHERE invoice_id = ANY($1) ORDER BY id`, invoiceIDs)
	if err != nil {
		return nil, fmt.Errorf("list cryptopay payments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanCryptoPayment(rows)
		if err != nil {
			return nil, err
		}
		out[p.InvoiceID] = append(out[p.InvoiceID], p)
	}
	return out, rows.Err()
}

func (s *CryptoPayStore) UpsertPayment(ctx context.Context, p domain.CryptoPayment) (domain.CryptoPayment, error) {
	if p.InvoiceID <= 0 || p.TxHash == "" {
		return domain.CryptoPayment{}, domain.ErrCryptoInvoiceInvalid
	}
	out, err := scanCryptoPayment(s.db.QueryRow(ctx, `
INSERT INTO cryptopay_payments (invoice_id, tx_hash, tx_index, log_index, amount_raw, height, block_hash,
	confirmations, status, first_seen_at, updated_at)
VALUES ($1,$2,$3,$4,$5::numeric,$6,$7,$8,$9,$10,$11)
ON CONFLICT (invoice_id, tx_hash, tx_index) DO UPDATE SET
	log_index = EXCLUDED.log_index, amount_raw = EXCLUDED.amount_raw, height = EXCLUDED.height,
	block_hash = EXCLUDED.block_hash, confirmations = EXCLUDED.confirmations, status = EXCLUDED.status,
	updated_at = EXCLUDED.updated_at
RETURNING `+cryptoPaymentColumns,
		p.InvoiceID, p.TxHash, p.TxIndex, p.LogIndex, rawOrZero(p.AmountRaw), p.Height, p.BlockHash, p.Confirmations,
		string(p.Status), p.FirstSeenAt, p.UpdatedAt))
	if err != nil {
		return domain.CryptoPayment{}, fmt.Errorf("upsert cryptopay payment: %w", err)
	}
	return out, nil
}

func (s *CryptoPayStore) UpdateInvoiceProgress(ctx context.Context, p domain.CryptoInvoiceProgress) (domain.CryptoInvoice, error) {
	if p.Status.Credited() {
		// Moving between credited and overpaid is allowed only for an
		// invoice that is already credited (the WHERE below); crediting
		// itself goes through CreditInvoice.
		inv, err := scanCryptoInvoice(s.db.QueryRow(ctx, `
UPDATE cryptopay_invoices SET status = $2, received_raw = $3::numeric, confirmed_raw = $4::numeric,
	surplus_raw = $5::numeric, updated_at = $6
WHERE id = $1 AND status IN ('credited','overpaid')
RETURNING `+cryptoInvoiceColumns, p.InvoiceID, string(p.Status), rawOrZero(p.ReceivedRaw), rawOrZero(p.ConfirmedRaw),
			rawOrZero(p.SurplusRaw), p.UpdatedAt))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
		}
		if err != nil {
			return domain.CryptoInvoice{}, fmt.Errorf("update cryptopay invoice: %w", err)
		}
		return inv, nil
	}
	inv, err := scanCryptoInvoice(s.db.QueryRow(ctx, `
UPDATE cryptopay_invoices SET
	status = CASE WHEN status IN ('credited','overpaid') THEN status ELSE $2 END,
	received_raw = $3::numeric, confirmed_raw = $4::numeric, surplus_raw = $5::numeric,
	paid_at = COALESCE(paid_at, $6), updated_at = $7
WHERE id = $1
RETURNING `+cryptoInvoiceColumns, p.InvoiceID, string(p.Status), rawOrZero(p.ReceivedRaw), rawOrZero(p.ConfirmedRaw),
		rawOrZero(p.SurplusRaw), nullTime(p.PaidAt), p.UpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if err != nil {
		return domain.CryptoInvoice{}, fmt.Errorf("update cryptopay invoice: %w", err)
	}
	return inv, nil
}

func (s *CryptoPayStore) MarkScanned(ctx context.Context, invoiceIDs []int64, height int64) error {
	if len(invoiceIDs) == 0 {
		return nil
	}
	if _, err := s.db.Exec(ctx, `UPDATE cryptopay_invoices SET scanned_height = $2 WHERE id = ANY($1) AND scanned_height < $2`, invoiceIDs, height); err != nil {
		return fmt.Errorf("mark cryptopay invoices scanned: %w", err)
	}
	return nil
}

func (s *CryptoPayStore) SetInvoiceMessage(ctx context.Context, invoiceID int64, messageID int) error {
	tag, err := s.db.Exec(ctx, `UPDATE cryptopay_invoices SET bot_message_id = $2 WHERE id = $1`, invoiceID, messageID)
	if err != nil {
		return fmt.Errorf("set cryptopay invoice message: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrCryptoInvoiceNotFound
	}
	return nil
}

// CreditInvoice locks the invoice, claims its cryptopay_credits row and
// credits the Stars with the ledger's own Credit -- all one transaction.
func (s *CryptoPayStore) CreditInvoice(ctx context.Context, req domain.CryptoCreditRequest) (domain.CryptoCreditResult, error) {
	if !req.Status.Credited() || req.Actor == "" || req.Date.IsZero() {
		return domain.CryptoCreditResult{}, domain.ErrCryptoInvoiceInvalid
	}
	var out domain.CryptoCreditResult
	err := withTx(ctx, s.db, "credit cryptopay invoice", func(tx pgx.Tx) error {
		inv, err := scanCryptoInvoice(tx.QueryRow(ctx, `SELECT `+cryptoInvoiceColumns+` FROM cryptopay_invoices WHERE id = $1 FOR UPDATE`, req.InvoiceID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrCryptoInvoiceNotFound
		}
		if err != nil {
			return fmt.Errorf("lock cryptopay invoice: %w", err)
		}
		if inv.Status.Credited() {
			out.Invoice = inv
			return nil
		}
		if inv.UserID <= 0 {
			return domain.ErrCryptoInvoiceOwnerGone
		}
		tag, err := tx.Exec(ctx, `
INSERT INTO cryptopay_credits (invoice_id, user_id, stars, tx_hash, actor, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (invoice_id) DO NOTHING`, inv.ID, inv.UserID, inv.Stars, req.TxHash, req.Actor, req.Date)
		if err != nil {
			return fmt.Errorf("insert cryptopay credit: %w", err)
		}
		if tag.RowsAffected() == 0 {
			out.Invoice = inv
			return nil
		}
		bal, err := NewStarsStore(tx).Credit(ctx, inv.UserID, inv.Stars, domain.StarsReasonCryptoPurchase, domain.Peer{},
			int(req.Date.Unix()), req.Title, req.Description)
		if err != nil {
			return err
		}
		updated, err := scanCryptoInvoice(tx.QueryRow(ctx, `
UPDATE cryptopay_invoices SET status = $2, received_raw = $3::numeric, confirmed_raw = $4::numeric,
	surplus_raw = $5::numeric, late = $6, paid_at = COALESCE(paid_at, $7), credited_at = $7, stars_credited = stars,
	credit_tx_hash = $8, credited_by = $9, note = CASE WHEN $10 = '' THEN note ELSE $10 END, updated_at = $7
WHERE id = $1
RETURNING `+cryptoInvoiceColumns, inv.ID, string(req.Status), rawOrZero(req.ReceivedRaw), rawOrZero(req.ConfirmedRaw),
			rawOrZero(req.SurplusRaw), req.Late, req.Date, req.TxHash, req.Actor, req.Note))
		if err != nil {
			return fmt.Errorf("mark cryptopay invoice credited: %w", err)
		}
		out = domain.CryptoCreditResult{Invoice: updated, Balance: bal, Credited: true}
		return nil
	})
	if err != nil {
		return domain.CryptoCreditResult{}, err
	}
	return out, nil
}

func (s *CryptoPayStore) ResolveInvoice(ctx context.Context, req domain.CryptoResolveRequest) (domain.CryptoInvoice, error) {
	if req.Actor == "" || req.Date.IsZero() {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	inv, err := scanCryptoInvoice(s.db.QueryRow(ctx, `
UPDATE cryptopay_invoices SET
	credited_at = COALESCE(credited_at, $3),
	credited_by = CASE WHEN status IN ('credited','overpaid') THEN credited_by ELSE $2 END,
	status = 'credited',
	surplus_resolved_raw = surplus_raw,
	note = CASE WHEN $4 = '' THEN note ELSE $4 END,
	updated_at = $3
WHERE id = $1
RETURNING `+cryptoInvoiceColumns, req.InvoiceID, req.Actor, req.Date, req.Note))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if err != nil {
		return domain.CryptoInvoice{}, fmt.Errorf("resolve cryptopay invoice: %w", err)
	}
	return inv, nil
}

func (s *CryptoPayStore) GetCursor(ctx context.Context, chain string) ([]byte, error) {
	var cur []byte
	err := s.db.QueryRow(ctx, `SELECT cursor FROM cryptopay_cursors WHERE chain = $1`, chain).Scan(&cur)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get cryptopay cursor: %w", err)
	}
	return cur, nil
}

func (s *CryptoPayStore) SetCursor(ctx context.Context, chain string, cursor []byte) error {
	if cursor == nil {
		cursor = []byte{}
	}
	if _, err := s.db.Exec(ctx, `
INSERT INTO cryptopay_cursors (chain, cursor, updated_at) VALUES ($1, $2, now())
ON CONFLICT (chain) DO UPDATE SET cursor = EXCLUDED.cursor, updated_at = now()`, chain, cursor); err != nil {
		return fmt.Errorf("set cryptopay cursor: %w", err)
	}
	return nil
}

func (s *CryptoPayStore) AnonymizeUser(ctx context.Context, userID int64, now time.Time) error {
	return anonymizeCryptoPayUser(ctx, s.db, userID, now)
}

// anonymizeCryptoPayUser keeps a deleted account's invoices for accounting
// but detaches them from the account: user_id becomes 0, the bot message
// link goes, and invoices still waiting for money are expired.
func anonymizeCryptoPayUser(ctx context.Context, db sqlcgen.DBTX, userID int64, now time.Time) error {
	if userID <= 0 {
		return nil
	}
	if _, err := db.Exec(ctx, `
UPDATE cryptopay_invoices SET user_id = 0, bot_message_id = 0,
	status = CASE WHEN status IN ('pending','seen','underpaid') THEN 'expired' ELSE status END,
	updated_at = $2
WHERE user_id = $1`, userID, now); err != nil {
		return fmt.Errorf("anonymize cryptopay invoices: %w", err)
	}
	if _, err := db.Exec(ctx, `UPDATE cryptopay_credits SET user_id = 0 WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("anonymize cryptopay credits: %w", err)
	}
	return nil
}

// --- admin wallet (migration 20261214800000_cryptopay_settings) ---------------

func (s *CryptoPayStore) GetSettingsOverride(ctx context.Context) (domain.CryptoPaySettingsOverride, error) {
	var o domain.CryptoPaySettingsOverride
	err := s.db.QueryRow(ctx, `
SELECT enabled, xpub, chains, rpc_url, confirmations, version, updated_by, updated_at
FROM cryptopay_settings WHERE id = 1`).Scan(&o.Enabled, &o.XPub, &o.Chains, &o.RPCURL, &o.Confirmations, &o.Version, &o.UpdatedBy, &o.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoPaySettingsOverride{}, nil
	}
	if err != nil {
		return domain.CryptoPaySettingsOverride{}, fmt.Errorf("get cryptopay settings: %w", err)
	}
	return o, nil
}

func (s *CryptoPayStore) SaveSettingsOverride(ctx context.Context, o domain.CryptoPaySettingsOverride, expectedVersion int64) (domain.CryptoPaySettingsOverride, error) {
	if expectedVersion < 0 {
		return domain.CryptoPaySettingsOverride{}, domain.ErrCryptoPaySettingsConflict
	}
	updatedAt := o.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now()
	}
	// Version 0 means "no row yet": only the first INSERT can win. Otherwise
	// only the row still at the expected version is updated.
	var row pgx.Row
	if expectedVersion == 0 {
		row = s.db.QueryRow(ctx, `
INSERT INTO cryptopay_settings (id, enabled, xpub, chains, rpc_url, confirmations, version, updated_by, updated_at)
VALUES (1, $1, $2, $3, $4, $5, 1, $6, $7)
ON CONFLICT (id) DO NOTHING
RETURNING enabled, xpub, chains, rpc_url, confirmations, version, updated_by, updated_at`,
			o.Enabled, o.XPub, o.Chains, o.RPCURL, o.Confirmations, o.UpdatedBy, updatedAt)
	} else {
		row = s.db.QueryRow(ctx, `
UPDATE cryptopay_settings SET enabled = $1, xpub = $2, chains = $3, rpc_url = $4, confirmations = $5,
	version = version + 1, updated_by = $6, updated_at = $7
WHERE id = 1 AND version = $8
RETURNING enabled, xpub, chains, rpc_url, confirmations, version, updated_by, updated_at`,
			o.Enabled, o.XPub, o.Chains, o.RPCURL, o.Confirmations, o.UpdatedBy, updatedAt, expectedVersion)
	}
	var out domain.CryptoPaySettingsOverride
	err := row.Scan(&out.Enabled, &out.XPub, &out.Chains, &out.RPCURL, &out.Confirmations, &out.Version, &out.UpdatedBy, &out.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoPaySettingsOverride{}, domain.ErrCryptoPaySettingsConflict
	}
	if err != nil {
		return domain.CryptoPaySettingsOverride{}, fmt.Errorf("save cryptopay settings: %w", err)
	}
	return out, nil
}

func (s *CryptoPayStore) ListDepositAddresses(ctx context.Context, limit int) ([]domain.CryptoDepositAddress, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.db.Query(ctx, `
SELECT chain, key_id, derivation_index, min(address), count(*),
	count(*) FILTER (WHERE status IN ('pending','seen','underpaid')),
	max(address_url_template), min(created_at), max(created_at)
FROM cryptopay_invoices
GROUP BY chain, key_id, derivation_index
ORDER BY chain, key_id, derivation_index
LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list cryptopay deposit addresses: %w", err)
	}
	defer rows.Close()
	var out []domain.CryptoDepositAddress
	for rows.Next() {
		var a domain.CryptoDepositAddress
		if err := rows.Scan(&a.Chain, &a.KeyID, &a.DerivationIndex, &a.Address, &a.Invoices, &a.OpenInvoices,
			&a.AddressURLTemplate, &a.FirstInvoiceAt, &a.LastInvoiceAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *CryptoPayStore) ListPendingPayments(ctx context.Context, limit int) ([]domain.CryptoPendingPayment, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(ctx, `
SELECT i.id, i.chain, i.asset, i.decimals, i.address, p.tx_hash, p.amount_raw::text, p.confirmations,
	i.confirmations, i.status, i.tx_url_template, p.first_seen_at
FROM cryptopay_payments p
JOIN cryptopay_invoices i ON i.id = p.invoice_id
WHERE p.status = 'seen'
ORDER BY p.first_seen_at DESC, p.id DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending cryptopay payments: %w", err)
	}
	defer rows.Close()
	var out []domain.CryptoPendingPayment
	for rows.Next() {
		var p domain.CryptoPendingPayment
		var status string
		if err := rows.Scan(&p.InvoiceID, &p.Chain, &p.Asset, &p.Decimals, &p.Address, &p.TxHash, &p.AmountRaw, &p.Confirmations,
			&p.Required, &status, &p.TxURLTemplate, &p.FirstSeenAt); err != nil {
			return nil, err
		}
		p.InvoiceStatus = domain.CryptoInvoiceStatus(status)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *CryptoPayStore) CountOpenInvoicesByKey(ctx context.Context, now time.Time) ([]domain.CryptoOpenInvoices, error) {
	rows, err := s.db.Query(ctx, `
SELECT chain, key_id, count(*) FROM cryptopay_invoices
WHERE (status IN ('pending','underpaid') AND expires_at > $1) OR status = 'seen'
GROUP BY chain, key_id
ORDER BY chain, key_id`, now)
	if err != nil {
		return nil, fmt.Errorf("count open cryptopay invoices by key: %w", err)
	}
	defer rows.Close()
	var out []domain.CryptoOpenInvoices
	for rows.Next() {
		var o domain.CryptoOpenInvoices
		if err := rows.Scan(&o.Chain, &o.KeyID, &o.Count); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
