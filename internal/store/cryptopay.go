package store

import (
	"context"
	"time"

	"telesrv/internal/domain"
)

// CryptoPayStore persists the crypto payment receiver (app/cryptopay):
// invoices, the transfers seen for them, the per-key derivation index and the
// per-chain scan cursor.
type CryptoPayStore interface {
	// AllocateDerivationIndex atomically returns the next unused derivation
	// index for keyID (0, 1, 2, ...). An index is never handed out twice,
	// even across restarts.
	AllocateDerivationIndex(ctx context.Context, keyID string) (int64, error)
	// CreateInvoice stores a new invoice and returns it with its id.
	CreateInvoice(ctx context.Context, inv domain.CryptoInvoice) (domain.CryptoInvoice, error)
	// GetInvoice loads one invoice.
	GetInvoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error)
	// CountOpenInvoices counts userID's invoices that are still open
	// (pending/seen/underpaid/paid) and not past expiresAfter.
	CountOpenInvoices(ctx context.Context, userID int64, expiresAfter time.Time) (int, error)
	// ListWatchedInvoices returns chain's invoices the watcher still looks
	// at: every open invoice, plus expired/credited ones whose ExpiresAt is
	// after lateSince (late payments and surplus), oldest first.
	ListWatchedInvoices(ctx context.Context, chain string, lateSince time.Time, limit int) ([]domain.CryptoInvoice, error)
	// ListPayments returns the payments of the given invoices, keyed by
	// invoice id.
	ListPayments(ctx context.Context, invoiceIDs []int64) (map[int64][]domain.CryptoPayment, error)
	// UpsertPayment inserts a payment or updates the existing one with the
	// same (InvoiceID, TxHash, TxIndex); FirstSeenAt of an existing row is
	// kept.
	UpsertPayment(ctx context.Context, p domain.CryptoPayment) (domain.CryptoPayment, error)
	// UpdateInvoiceProgress writes the watcher's observation. It never
	// moves a credited/overpaid invoice back to an uncredited status: for
	// those only the amounts, surplus and scanned height change (and status
	// between credited and overpaid).
	UpdateInvoiceProgress(ctx context.Context, p domain.CryptoInvoiceProgress) (domain.CryptoInvoice, error)
	// MarkScanned advances ScannedHeight of the given invoices.
	MarkScanned(ctx context.Context, invoiceIDs []int64, height int64) error
	// SetInvoiceMessage records the bot message showing the invoice.
	SetInvoiceMessage(ctx context.Context, invoiceID int64, messageID int) error
	// CreditInvoice credits the invoice's Stars through the Stars ledger and
	// marks it credited in one transaction; idempotent per invoice.
	CreditInvoice(ctx context.Context, req domain.CryptoCreditRequest) (domain.CryptoCreditResult, error)
	// ResolveInvoice marks an invoice handled without crediting Stars: an
	// overpaid invoice's surplus becomes resolved, an uncredited invoice
	// becomes credited with StarsCredited=0.
	ResolveInvoice(ctx context.Context, req domain.CryptoResolveRequest) (domain.CryptoInvoice, error)
	// GetCursor / SetCursor persist a chain driver's opaque scan cursor.
	GetCursor(ctx context.Context, chain string) ([]byte, error)
	SetCursor(ctx context.Context, chain string, cursor []byte) error
	// AnonymizeUser detaches a deleted account from its invoices: they are
	// kept for accounting with UserID=0, and the open ones are expired.
	AnonymizeUser(ctx context.Context, userID int64, now time.Time) error

	// GetSettingsOverride returns the admin panel's settings override (the
	// zero value, Version 0, when none was ever saved).
	GetSettingsOverride(ctx context.Context) (domain.CryptoPaySettingsOverride, error)
	// SaveSettingsOverride replaces the override when its stored version is
	// still expectedVersion (else domain.ErrCryptoPaySettingsConflict) and
	// returns it with the new version.
	SaveSettingsOverride(ctx context.Context, o domain.CryptoPaySettingsOverride, expectedVersion int64) (domain.CryptoPaySettingsOverride, error)
	// ListDepositAddresses returns every address that ever had an invoice,
	// grouped per chain/key/index, lowest index first (at most limit).
	ListDepositAddresses(ctx context.Context, limit int) ([]domain.CryptoDepositAddress, error)
	// ListPendingPayments returns transfers seen but not confirmed yet,
	// newest first (at most limit).
	ListPendingPayments(ctx context.Context, limit int) ([]domain.CryptoPendingPayment, error)
	// CountOpenInvoicesByKey counts invoices still payable at now or with a
	// payment in flight, per chain and key.
	CountOpenInvoicesByKey(ctx context.Context, now time.Time) ([]domain.CryptoOpenInvoices, error)

	// GetHotWallet returns the server wallet (false when none was created).
	GetHotWallet(ctx context.Context) (domain.CryptoHotWallet, bool, error)
	// CreateHotWallet stores the server wallet once
	// (domain.ErrCryptoHotWalletExists when one exists).
	CreateHotWallet(ctx context.Context, w domain.CryptoHotWallet) (domain.CryptoHotWallet, error)

	// CreateCheckout stores a new app checkout.
	CreateCheckout(ctx context.Context, c domain.CryptoCheckout) error
	// GetCheckout loads one checkout (false when unknown).
	GetCheckout(ctx context.Context, id string) (domain.CryptoCheckout, bool, error)
	// AttachCheckoutInvoice records the invoice the checkout page created and
	// moves the checkout's expiry to expiresAt (never earlier). At most
	// maxInvoices per checkout (domain.ErrCryptoInvoiceInvalid beyond).
	AttachCheckoutInvoice(ctx context.Context, id string, invoiceID int64, expiresAt time.Time, maxInvoices int) (domain.CryptoCheckout, error)
	// ListCheckoutInvoices returns the invoices a checkout created.
	ListCheckoutInvoices(ctx context.Context, checkoutID string) ([]domain.CryptoInvoice, error)

	// RecordSweep stores a withdrawal the server signed; ListSweeps returns
	// the latest ones, newest first.
	RecordSweep(ctx context.Context, sw domain.CryptoSweep) error
	ListSweeps(ctx context.Context, limit int) ([]domain.CryptoSweep, error)
}

// CryptoPayProviderStore persists the hosted payment provider path of the
// receiver (app/cryptopay provider.go, NOWPayments): its settings, the
// provider invoice of each of our invoices and the provider's payments.
// Provider invoices are ordinary cryptopay invoices (Provider != ""), so
// crediting, checkouts and the admin history are shared with the server
// wallet path; the chain watcher and the wallet never see them.
type CryptoPayProviderStore interface {
	// GetProviderSettings returns the provider settings (the zero value,
	// Version 0, when none were ever saved).
	GetProviderSettings(ctx context.Context) (domain.CryptoPayProviderSettings, error)
	// SaveProviderSettings replaces them when the stored version is still
	// expectedVersion (else domain.ErrCryptoPaySettingsConflict) and returns
	// them with the new version.
	SaveProviderSettings(ctx context.Context, s domain.CryptoPayProviderSettings, expectedVersion int64) (domain.CryptoPayProviderSettings, error)
	// SetInvoiceProvider records the provider's invoice id and hosted page
	// URL of our invoice (once; a second call with another id fails with
	// domain.ErrCryptoInvoiceInvalid).
	SetInvoiceProvider(ctx context.Context, invoiceID int64, providerInvoiceID, providerURL string) (domain.CryptoInvoice, error)
	// UpsertProviderPayment inserts or updates a provider payment (keyed by
	// Provider and PaymentID; CreatedAt of an existing row is kept, Verified
	// never goes back to false). A payment id already stored for another
	// invoice fails with domain.ErrCryptoProviderPaymentConflict.
	UpsertProviderPayment(ctx context.Context, p domain.CryptoProviderPayment) (domain.CryptoProviderPayment, error)
	// ListProviderPayments returns an invoice's provider payments, oldest
	// first.
	ListProviderPayments(ctx context.Context, invoiceID int64) ([]domain.CryptoProviderPayment, error)
	// UpdateProviderInvoiceState writes the provider path's view of an
	// invoice. A credited/overpaid invoice keeps its status.
	UpdateProviderInvoiceState(ctx context.Context, st domain.CryptoProviderInvoiceState) (domain.CryptoInvoice, error)
	// ListProviderInvoicesToPoll returns provider's invoices created after
	// since that are not credited yet or still have a payment that is not
	// final and verified, oldest first (at most limit).
	ListProviderInvoicesToPoll(ctx context.Context, provider string, since time.Time, limit int) ([]domain.CryptoInvoice, error)
	// SettleProviderPayment records the operator's decision on a payment
	// (crediting the invoice's Stars for it when req.Credit), at most once
	// per payment: a payment that already has a decision is returned
	// unchanged with Settled false.
	SettleProviderPayment(ctx context.Context, req domain.CryptoProviderPaymentSettle) (domain.CryptoProviderPaymentSettleResult, error)
	// ListOpenExtraProviderPayments returns provider's undecided extra
	// payments (see domain.CryptoProviderPayment.Resolution): finished or
	// partially paid, on an invoice already settled by another payment.
	ListOpenExtraProviderPayments(ctx context.Context, provider string, limit int) ([]domain.CryptoProviderPayment, error)
}
