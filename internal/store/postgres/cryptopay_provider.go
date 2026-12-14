package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Hosted payment provider path of the crypto receiver (migration
// 20261216200000_cryptopay_nowpayments).

var _ store.CryptoPayProviderStore = (*CryptoPayStore)(nil)

const cryptoProviderSettingsColumns = `provider, nowpayments_api_key_sealed, nowpayments_ipn_secret_sealed, nowpayments_key_check,
	nowpayments_api_key_hint, nowpayments_ipn_secret_hint, nowpayments_sandbox, version, updated_by, updated_at`

func scanCryptoProviderSettings(row pgx.Row) (domain.CryptoPayProviderSettings, error) {
	var o domain.CryptoPayProviderSettings
	err := row.Scan(&o.Provider, &o.NowPaymentsAPIKeySealed, &o.NowPaymentsIPNSecretSealed, &o.NowPaymentsKeyCheck,
		&o.NowPaymentsAPIKeyHint, &o.NowPaymentsIPNSecretHint, &o.NowPaymentsSandbox, &o.Version, &o.UpdatedBy, &o.UpdatedAt)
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
	nowpayments_key_check, nowpayments_api_key_hint, nowpayments_ipn_secret_hint, nowpayments_sandbox, version, updated_by, updated_at)
VALUES (1, $1, $2, $3, $4, $5, $6, $7, 1, $8, $9)
ON CONFLICT (id) DO UPDATE SET provider = EXCLUDED.provider,
	nowpayments_api_key_sealed = EXCLUDED.nowpayments_api_key_sealed,
	nowpayments_ipn_secret_sealed = EXCLUDED.nowpayments_ipn_secret_sealed,
	nowpayments_key_check = EXCLUDED.nowpayments_key_check,
	nowpayments_api_key_hint = EXCLUDED.nowpayments_api_key_hint,
	nowpayments_ipn_secret_hint = EXCLUDED.nowpayments_ipn_secret_hint,
	nowpayments_sandbox = EXCLUDED.nowpayments_sandbox,
	version = 1, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at
WHERE cryptopay_provider_settings.version = 0
RETURNING `+cryptoProviderSettingsColumns,
			o.Provider, o.NowPaymentsAPIKeySealed, o.NowPaymentsIPNSecretSealed, o.NowPaymentsKeyCheck,
			o.NowPaymentsAPIKeyHint, o.NowPaymentsIPNSecretHint, o.NowPaymentsSandbox, o.UpdatedBy, o.UpdatedAt))
	} else {
		saved, err = scanCryptoProviderSettings(s.db.QueryRow(ctx, `
UPDATE cryptopay_provider_settings SET provider = $1, nowpayments_api_key_sealed = $2, nowpayments_ipn_secret_sealed = $3,
	nowpayments_key_check = $4, nowpayments_api_key_hint = $5, nowpayments_ipn_secret_hint = $6, nowpayments_sandbox = $7,
	version = version + 1, updated_by = $8, updated_at = $9
WHERE id = 1 AND version = $10
RETURNING `+cryptoProviderSettingsColumns,
			o.Provider, o.NowPaymentsAPIKeySealed, o.NowPaymentsIPNSecretSealed, o.NowPaymentsKeyCheck,
			o.NowPaymentsAPIKeyHint, o.NowPaymentsIPNSecretHint, o.NowPaymentsSandbox, o.UpdatedBy, o.UpdatedAt, expectedVersion))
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
	actually_paid, price_amount, price_currency, outcome_amount, outcome_currency, verified, created_at, updated_at, checked_at`

func scanCryptoProviderPayment(row pgx.Row) (domain.CryptoProviderPayment, error) {
	var p domain.CryptoProviderPayment
	var checked *time.Time
	err := row.Scan(&p.Provider, &p.PaymentID, &p.InvoiceID, &p.ParentPaymentID, &p.Status, &p.PayCurrency, &p.PayAmount,
		&p.ActuallyPaid, &p.PriceAmount, &p.PriceCurrency, &p.OutcomeAmount, &p.OutcomeCurrency, &p.Verified,
		&p.CreatedAt, &p.UpdatedAt, &checked)
	if checked != nil {
		p.CheckedAt = *checked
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
SELECT `+cryptoInvoiceColumns+` FROM cryptopay_invoices
WHERE provider = $1 AND status NOT IN ('credited','overpaid') AND created_at > $2
ORDER BY created_at, id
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
