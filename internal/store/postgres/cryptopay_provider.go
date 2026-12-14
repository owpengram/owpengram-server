package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Hosted payment provider path of the crypto receiver (migrations
// 20261216200000_cryptopay_nowpayments, 20261217200000_cryptopay_nowpayments_fees).

var _ store.CryptoPayProviderStore = (*CryptoPayStore)(nil)

const cryptoProviderSettingsColumns = `provider, nowpayments_api_key_sealed, nowpayments_ipn_secret_sealed, nowpayments_key_check,
	nowpayments_api_key_hint, nowpayments_ipn_secret_hint, nowpayments_sandbox, nowpayments_merchant_pays_fee,
	nowpayments_payout_currency, version, updated_by, updated_at`

func scanCryptoProviderSettings(row pgx.Row) (domain.CryptoPayProviderSettings, error) {
	var o domain.CryptoPayProviderSettings
	err := row.Scan(&o.Provider, &o.NowPaymentsAPIKeySealed, &o.NowPaymentsIPNSecretSealed, &o.NowPaymentsKeyCheck,
		&o.NowPaymentsAPIKeyHint, &o.NowPaymentsIPNSecretHint, &o.NowPaymentsSandbox, &o.NowPaymentsMerchantPaysFee,
		&o.NowPaymentsPayoutCurrency, &o.Version, &o.UpdatedBy, &o.UpdatedAt)
	return o, err
}

func (s *CryptoPayStore) GetProviderSettings(ctx context.Context) (domain.CryptoPayProviderSettings, error) {
	o, err := scanCryptoProviderSettings(s.db.QueryRow(ctx, `SELECT `+cryptoProviderSettingsColumns+` FROM cryptopay_provider_settings WHERE id = 1`))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoPayProviderSettings{}, nil
	}
	if err != nil {
		return domain.CryptoPayProviderSettings{}, fmt.Errorf("get cryptopay provider settings: %w", err)
	}
	return o, nil
}

func (s *CryptoPayStore) SaveProviderSettings(ctx context.Context, o domain.CryptoPayProviderSettings, expectedVersion int64) (domain.CryptoPayProviderSettings, error) {
	if o.UpdatedAt.IsZero() {
		o.UpdatedAt = time.Now()
	}
	var (
		saved domain.CryptoPayProviderSettings
		err   error
	)
	if expectedVersion == 0 {
		saved, err = scanCryptoProviderSettings(s.db.QueryRow(ctx, `
INSERT INTO cryptopay_provider_settings (id, provider, nowpayments_api_key_sealed, nowpayments_ipn_secret_sealed,
	nowpayments_key_check, nowpayments_api_key_hint, nowpayments_ipn_secret_hint, nowpayments_sandbox,
	nowpayments_merchant_pays_fee, nowpayments_payout_currency, version, updated_by, updated_at)
VALUES (1, $1, $2, $3, $4, $5, $6, $7, $10, $11, 1, $8, $9)
ON CONFLICT (id) DO UPDATE SET provider = EXCLUDED.provider,
	nowpayments_api_key_sealed = EXCLUDED.nowpayments_api_key_sealed,
	nowpayments_ipn_secret_sealed = EXCLUDED.nowpayments_ipn_secret_sealed,
	nowpayments_key_check = EXCLUDED.nowpayments_key_check,
	nowpayments_api_key_hint = EXCLUDED.nowpayments_api_key_hint,
	nowpayments_ipn_secret_hint = EXCLUDED.nowpayments_ipn_secret_hint,
	nowpayments_sandbox = EXCLUDED.nowpayments_sandbox,
	nowpayments_merchant_pays_fee = EXCLUDED.nowpayments_merchant_pays_fee,
	nowpayments_payout_currency = EXCLUDED.nowpayments_payout_currency,
	version = 1, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at
WHERE cryptopay_provider_settings.version = 0
RETURNING `+cryptoProviderSettingsColumns,
			o.Provider, o.NowPaymentsAPIKeySealed, o.NowPaymentsIPNSecretSealed, o.NowPaymentsKeyCheck,
			o.NowPaymentsAPIKeyHint, o.NowPaymentsIPNSecretHint, o.NowPaymentsSandbox, o.UpdatedBy, o.UpdatedAt,
			o.NowPaymentsMerchantPaysFee, o.NowPaymentsPayoutCurrency))
	} else {
		saved, err = scanCryptoProviderSettings(s.db.QueryRow(ctx, `
UPDATE cryptopay_provider_settings SET provider = $1, nowpayments_api_key_sealed = $2, nowpayments_ipn_secret_sealed = $3,
	nowpayments_key_check = $4, nowpayments_api_key_hint = $5, nowpayments_ipn_secret_hint = $6, nowpayments_sandbox = $7,
	nowpayments_merchant_pays_fee = $11, nowpayments_payout_currency = $12,
	version = version + 1, updated_by = $8, updated_at = $9
WHERE id = 1 AND version = $10
RETURNING `+cryptoProviderSettingsColumns,
			o.Provider, o.NowPaymentsAPIKeySealed, o.NowPaymentsIPNSecretSealed, o.NowPaymentsKeyCheck,
			o.NowPaymentsAPIKeyHint, o.NowPaymentsIPNSecretHint, o.NowPaymentsSandbox, o.UpdatedBy, o.UpdatedAt, expectedVersion,
			o.NowPaymentsMerchantPaysFee, o.NowPaymentsPayoutCurrency))
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoPayProviderSettings{}, domain.ErrCryptoPaySettingsConflict
	}
	if err != nil {
		return domain.CryptoPayProviderSettings{}, fmt.Errorf("save cryptopay provider settings: %w", err)
	}
	return saved, nil
}

func (s *CryptoPayStore) SetInvoiceProvider(ctx context.Context, invoiceID int64, providerInvoiceID, providerURL string) (domain.CryptoInvoice, error) {
	if providerInvoiceID == "" {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	inv, err := scanCryptoInvoice(s.db.QueryRow(ctx, `
UPDATE cryptopay_invoices SET provider_invoice_id = $2, provider_url = $3, updated_at = now()
WHERE id = $1 AND provider <> '' AND (provider_invoice_id = '' OR provider_invoice_id = $2)
RETURNING `+cryptoInvoiceColumns, invoiceID, providerInvoiceID, providerURL))
	if errors.Is(err, pgx.ErrNoRows) {
		if _, ok, gerr := s.GetInvoice(ctx, invoiceID); gerr == nil && !ok {
			return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
		}
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	if err != nil {
		return domain.CryptoInvoice{}, fmt.Errorf("set cryptopay invoice provider: %w", err)
	}
	return inv, nil
}

const cryptoProviderPaymentColumns = `provider, payment_id, invoice_id, parent_payment_id, status, pay_currency, pay_amount,
	actually_paid, price_amount, price_currency, outcome_amount, outcome_currency, verified, created_at, updated_at, checked_at,
	resolution, resolved_by, resolved_at, stars_credited, note`

// cryptoExtraPaymentSQL is domain.CryptoProviderPaymentIsExtra over
// cryptopay_provider_payments pp joined to its invoice i.
const cryptoExtraPaymentSQL = `(pp.resolution = '' AND pp.status IN ('finished','partially_paid')
	AND i.provider <> '' AND i.status IN ('credited','overpaid')
	AND ((i.stars_credited > 0 AND pp.payment_id <> i.credit_tx_hash)
		OR (i.stars_credited = 0 AND pp.created_at > i.credited_at)))`

func scanCryptoProviderPayment(row pgx.Row) (domain.CryptoProviderPayment, error) {
	var p domain.CryptoProviderPayment
	var checked, resolved *time.Time
	err := row.Scan(&p.Provider, &p.PaymentID, &p.InvoiceID, &p.ParentPaymentID, &p.Status, &p.PayCurrency, &p.PayAmount,
		&p.ActuallyPaid, &p.PriceAmount, &p.PriceCurrency, &p.OutcomeAmount, &p.OutcomeCurrency, &p.Verified,
		&p.CreatedAt, &p.UpdatedAt, &checked, &p.Resolution, &p.ResolvedBy, &resolved, &p.StarsCredited, &p.Note)
	if checked != nil {
		p.CheckedAt = *checked
	}
	if resolved != nil {
		p.ResolvedAt = *resolved
	}
	return p, err
}

func (s *CryptoPayStore) UpsertProviderPayment(ctx context.Context, p domain.CryptoProviderPayment) (domain.CryptoProviderPayment, error) {
	if p.Provider == "" || p.PaymentID == "" || p.InvoiceID <= 0 || p.Status == "" {
		return domain.CryptoProviderPayment{}, domain.ErrCryptoInvoiceInvalid
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = p.CreatedAt
	}
	out, err := scanCryptoProviderPayment(s.db.QueryRow(ctx, `
INSERT INTO cryptopay_provider_payments (provider, payment_id, invoice_id, parent_payment_id, status, pay_currency, pay_amount,
	actually_paid, price_amount, price_currency, outcome_amount, outcome_currency, verified, created_at, updated_at, checked_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
ON CONFLICT (provider, payment_id) DO UPDATE SET
	parent_payment_id = EXCLUDED.parent_payment_id, status = EXCLUDED.status, pay_currency = EXCLUDED.pay_currency,
	pay_amount = EXCLUDED.pay_amount, actually_paid = EXCLUDED.actually_paid, price_amount = EXCLUDED.price_amount,
	price_currency = EXCLUDED.price_currency, outcome_amount = EXCLUDED.outcome_amount,
	outcome_currency = EXCLUDED.outcome_currency,
	-- verified describes the row as it now stands: an unverified update
	-- keeps it only when nothing that matters for crediting changed.
	verified = EXCLUDED.verified OR (cryptopay_provider_payments.verified
		AND cryptopay_provider_payments.status = EXCLUDED.status
		AND cryptopay_provider_payments.parent_payment_id = EXCLUDED.parent_payment_id
		AND cryptopay_provider_payments.price_amount = EXCLUDED.price_amount
		AND cryptopay_provider_payments.price_currency = EXCLUDED.price_currency),
	updated_at = CASE WHEN cryptopay_provider_payments.status <> EXCLUDED.status
		OR cryptopay_provider_payments.actually_paid <> EXCLUDED.actually_paid
		THEN EXCLUDED.updated_at ELSE cryptopay_provider_payments.updated_at END,
	checked_at = COALESCE(EXCLUDED.checked_at, cryptopay_provider_payments.checked_at)
WHERE cryptopay_provider_payments.invoice_id = EXCLUDED.invoice_id
RETURNING `+cryptoProviderPaymentColumns,
		p.Provider, p.PaymentID, p.InvoiceID, p.ParentPaymentID, p.Status, p.PayCurrency, p.PayAmount, p.ActuallyPaid,
		p.PriceAmount, p.PriceCurrency, p.OutcomeAmount, p.OutcomeCurrency, p.Verified, p.CreatedAt, p.UpdatedAt, nullTime(p.CheckedAt)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoProviderPayment{}, domain.ErrCryptoProviderPaymentConflict
	}
	if err != nil {
		return domain.CryptoProviderPayment{}, fmt.Errorf("upsert cryptopay provider payment: %w", err)
	}
	return out, nil
}

func (s *CryptoPayStore) ListProviderPayments(ctx context.Context, invoiceID int64) ([]domain.CryptoProviderPayment, error) {
	rows, err := s.db.Query(ctx, `SELECT `+cryptoProviderPaymentColumns+` FROM cryptopay_provider_payments
WHERE invoice_id = $1 ORDER BY created_at, payment_id LIMIT 100`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("list cryptopay provider payments: %w", err)
	}
	defer rows.Close()
	var out []domain.CryptoProviderPayment
	for rows.Next() {
		p, err := scanCryptoProviderPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *CryptoPayStore) UpdateProviderInvoiceState(ctx context.Context, st domain.CryptoProviderInvoiceState) (domain.CryptoInvoice, error) {
	if !st.Status.Valid() || st.UpdatedAt.IsZero() {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceInvalid
	}
	inv, err := scanCryptoInvoice(s.db.QueryRow(ctx, `
UPDATE cryptopay_invoices SET
	status = CASE WHEN status IN ('credited','overpaid') THEN status ELSE $2 END,
	provider_payment_id = $3, provider_status = $4, pay_currency = $5, actually_paid = $6,
	outcome_amount = $7, outcome_currency = $8, updated_at = $9
WHERE id = $1 AND provider <> ''
RETURNING `+cryptoInvoiceColumns, st.InvoiceID, string(st.Status), st.ProviderPaymentID, st.ProviderStatus,
		st.PayCurrency, st.ActuallyPaid, st.OutcomeAmount, st.OutcomeCurrency, st.UpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if err != nil {
		return domain.CryptoInvoice{}, fmt.Errorf("update cryptopay provider invoice: %w", err)
	}
	return inv, nil
}

func (s *CryptoPayStore) ListProviderInvoicesToPoll(ctx context.Context, provider string, since time.Time, limit int) ([]domain.CryptoInvoice, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(ctx, `
SELECT `+cryptoInvoiceColumns+` FROM cryptopay_invoices i
WHERE i.provider = $1 AND i.created_at > $2 AND (i.status NOT IN ('credited','overpaid')
	OR EXISTS (SELECT 1 FROM cryptopay_provider_payments pp WHERE pp.invoice_id = i.id
		AND NOT (pp.verified AND pp.status IN ('finished','failed','refunded','expired'))))
ORDER BY i.created_at, i.id
LIMIT $3`, provider, since, limit)
	if err != nil {
		return nil, fmt.Errorf("list cryptopay provider invoices: %w", err)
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

func (s *CryptoPayStore) SettleProviderPayment(ctx context.Context, req domain.CryptoProviderPaymentSettle) (domain.CryptoProviderPaymentSettleResult, error) {
	if req.Provider == "" || req.PaymentID == "" || req.InvoiceID <= 0 || req.Actor == "" || req.Date.IsZero() {
		return domain.CryptoProviderPaymentSettleResult{}, domain.ErrCryptoInvoiceInvalid
	}
	var out domain.CryptoProviderPaymentSettleResult
	err := withTx(ctx, s.db, "settle cryptopay provider payment", func(tx pgx.Tx) error {
		inv, err := scanCryptoInvoice(tx.QueryRow(ctx, `SELECT `+cryptoInvoiceColumns+` FROM cryptopay_invoices WHERE id = $1 FOR UPDATE`, req.InvoiceID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrCryptoInvoiceNotFound
		}
		if err != nil {
			return fmt.Errorf("lock cryptopay invoice: %w", err)
		}
		p, err := scanCryptoProviderPayment(tx.QueryRow(ctx, `SELECT `+cryptoProviderPaymentColumns+`
FROM cryptopay_provider_payments WHERE provider = $1 AND payment_id = $2 AND invoice_id = $3 FOR UPDATE`,
			req.Provider, req.PaymentID, req.InvoiceID))
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrCryptoInvoiceNotFound
		}
		if err != nil {
			return fmt.Errorf("lock cryptopay provider payment: %w", err)
		}
		out.Invoice, out.Payment = inv, p
		if p.Resolution != "" {
			return nil
		}
		resolution, stars := domain.CryptoExtraPaymentResolved, int64(0)
		if req.Credit {
			if inv.UserID <= 0 {
				return domain.ErrCryptoInvoiceOwnerGone
			}
			target, from := inv.UserID, domain.Peer{}
			if inv.RecipientUserID > 0 && inv.RecipientUserID != inv.UserID {
				target, from = inv.RecipientUserID, domain.Peer{Type: domain.PeerTypeUser, ID: inv.UserID}
			}
			bal, err := NewStarsStore(tx).Credit(ctx, target, inv.Stars, domain.StarsReasonCryptoPurchase, from,
				int(req.Date.Unix()), req.Title, req.Description)
			if err != nil {
				return err
			}
			out.Balance, out.Credited = bal, true
			resolution, stars = domain.CryptoExtraPaymentCredited, inv.Stars
		}
		p, err = scanCryptoProviderPayment(tx.QueryRow(ctx, `
UPDATE cryptopay_provider_payments SET resolution = $3, resolved_by = $4, resolved_at = $5, stars_credited = $6, note = $7
WHERE provider = $1 AND payment_id = $2 AND resolution = ''
RETURNING `+cryptoProviderPaymentColumns, req.Provider, req.PaymentID, resolution, req.Actor, req.Date, stars, req.Note))
		if err != nil {
			return fmt.Errorf("settle cryptopay provider payment: %w", err)
		}
		out.Payment, out.Settled = p, true
		return nil
	})
	if err != nil {
		return domain.CryptoProviderPaymentSettleResult{}, err
	}
	return out, nil
}

func (s *CryptoPayStore) ListOpenExtraProviderPayments(ctx context.Context, provider string, limit int) ([]domain.CryptoProviderPayment, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(ctx, `SELECT `+qualifyColumns(cryptoProviderPaymentColumns, "pp")+`
FROM cryptopay_provider_payments pp JOIN cryptopay_invoices i ON i.id = pp.invoice_id
WHERE pp.provider = $1 AND `+cryptoExtraPaymentSQL+`
ORDER BY pp.created_at, pp.payment_id
LIMIT $2`, provider, limit)
	if err != nil {
		return nil, fmt.Errorf("list cryptopay extra provider payments: %w", err)
	}
	defer rows.Close()
	var out []domain.CryptoProviderPayment
	for rows.Next() {
		p, err := scanCryptoProviderPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// qualifyColumns prefixes every column of a comma separated list with alias.
func qualifyColumns(cols, alias string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}
