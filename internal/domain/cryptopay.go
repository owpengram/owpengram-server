package domain

import (
	"errors"
	"strings"
	"time"
)

// Crypto payments: Stars bought with on-chain coins through the server's own
// receiver (internal/app/cryptopay). It derives one fresh deposit address
// per invoice from the server wallet's extended public key (the wallet the
// admin panel creates, CryptoHotWallet) and watches the chain for transfers
// to it.
//
// Amounts are kept as decimal strings of the coin's base units (wei for ETH,
// 10^-6 for a 6-decimals token) so no backend ever rounds them through a
// float, and every chain's integer width fits (numeric(78,0) in Postgres).

// StarsReasonCryptoPurchase marks a Stars credit for a confirmed crypto
// invoice (app/cryptopay). The ledger row's description carries the invoice
// number and the transaction hash.
const StarsReasonCryptoPurchase StarsTransactionReason = "crypto_purchase"

// CryptoInvoiceStatus is one step of an invoice's life.
//
//	pending   -> nothing received yet
//	seen      -> the full amount arrived but is not yet confirmed deep enough
//	underpaid -> less than the amount arrived; the user may top up the same address
//	paid      -> confirmed in full but not credited (only while crediting, or
//	             when the owner account no longer exists)
//	credited  -> Stars credited (final)
//	overpaid  -> Stars credited, and more than the amount arrived; the surplus
//	             waits for manual handling
//	expired   -> the invoice ran out before the amount was paid; a late payment
//	             that still completes it is credited during the late window
type CryptoInvoiceStatus string

const (
	CryptoInvoicePending   CryptoInvoiceStatus = "pending"
	CryptoInvoiceSeen      CryptoInvoiceStatus = "seen"
	CryptoInvoiceUnderpaid CryptoInvoiceStatus = "underpaid"
	CryptoInvoicePaid      CryptoInvoiceStatus = "paid"
	CryptoInvoiceCredited  CryptoInvoiceStatus = "credited"
	CryptoInvoiceOverpaid  CryptoInvoiceStatus = "overpaid"
	CryptoInvoiceExpired   CryptoInvoiceStatus = "expired"
)

// Valid reports whether s is one of the known statuses.
func (s CryptoInvoiceStatus) Valid() bool {
	switch s {
	case CryptoInvoicePending, CryptoInvoiceSeen, CryptoInvoiceUnderpaid, CryptoInvoicePaid,
		CryptoInvoiceCredited, CryptoInvoiceOverpaid, CryptoInvoiceExpired:
		return true
	}
	return false
}

// Credited reports whether the invoice's Stars were already credited.
func (s CryptoInvoiceStatus) Credited() bool {
	return s == CryptoInvoiceCredited || s == CryptoInvoiceOverpaid
}

// CryptoInvoice is one Stars package priced in one coin, payable to its own
// deposit address.
type CryptoInvoice struct {
	ID     int64
	UserID int64 // 0 once the owning account was deleted (anonymised)
	// RecipientUserID gets the Stars of a gift (0 = UserID, the buyer).
	RecipientUserID int64
	// CheckoutID is the app checkout whose page created the invoice ("" =
	// created in @premiumbot).
	CheckoutID string

	Chain         string // chain key, e.g. "sepolia"
	Asset         string // coin symbol, e.g. "ETH", "USDC"
	AssetContract string // "" for the chain's native coin
	Decimals      int

	// KeyID names the extended public key the address was derived from (a
	// digest, never the key itself); DerivationIndex is the last path
	// element under it (m/44'/60'/0'/0/<index> for EVM).
	KeyID           string
	DerivationIndex int64
	Address         string

	Stars    int64
	USDCents int64
	RateUSD  string // locked USD price of one whole coin, decimal string

	AmountRaw    string // amount to pay, base units
	ReceivedRaw  string // seen in blocks (any depth), base units
	ConfirmedRaw string // with the required confirmations, base units
	SurplusRaw   string // confirmed beyond AmountRaw, base units
	// SurplusResolvedRaw is the surplus an operator has already handled
	// ("mark resolved"); the invoice is overpaid while SurplusRaw exceeds it.
	SurplusResolvedRaw string

	Confirmations int // required confirmations
	Status        CryptoInvoiceStatus
	Late          bool // completed by a payment first seen after ExpiresAt

	// StartHeight is the chain height when the invoice was created (minus a
	// small margin); ScannedHeight is the height the watcher has scanned up
	// to while this invoice was watched (0 = not scanned yet).
	StartHeight   int64
	ScannedHeight int64

	BotMessageID int // the invoice message in @premiumbot's own box, 0 = none

	// TxURLTemplate / AddressURLTemplate are the explorer links ("{tx}" /
	// "{address}" placeholders) snapshotted from the chain config.
	TxURLTemplate      string
	AddressURLTemplate string

	CreatedAt  time.Time
	ExpiresAt  time.Time
	PaidAt     time.Time // zero = not paid in full yet
	CreditedAt time.Time // zero = not credited

	StarsCredited int64
	CreditTxHash  string // transaction that completed the payment ("" for a manual credit without one)
	CreditedBy    string // "watcher" or "admin:<actor>"
	Note          string
	UpdatedAt     time.Time

	// Provider is the hosted payment provider of the invoice ("" = the
	// server's own wallet; CryptoProviderNowPayments). A provider invoice
	// has Chain = Provider, Asset "USD", Decimals 2 and AmountRaw = the USD
	// cents: the buyer picks the coin on the provider's page.
	Provider          string
	ProviderInvoiceID string // the provider's invoice id ("" until created there)
	ProviderURL       string // the provider's hosted payment page
	ProviderSandbox   bool   // created on the provider's sandbox
	// ProviderPaymentID .. OutcomeCurrency describe the provider payment
	// that decided the invoice's status (the credited one once credited).
	ProviderPaymentID string
	ProviderStatus    string // the provider's own payment status, e.g. "finished"
	PayCurrency       string // the coin the buyer chose, e.g. "btc"
	ActuallyPaid      string // in PayCurrency, decimal text as the provider reports it
	OutcomeAmount     string // what the merchant receives, decimal text
	OutcomeCurrency   string
}

// CryptoProviderNowPayments is the NOWPayments hosted invoice provider.
const CryptoProviderNowPayments = "nowpayments"

// CryptoProviderPayment is one payment the provider reports for one of our
// invoices (a NOWPayments invoice gets a payment per coin the buyer picks,
// and repeated deposits get child payments). (Provider, PaymentID) is
// unique and always belongs to one invoice.
type CryptoProviderPayment struct {
	Provider        string
	PaymentID       string
	InvoiceID       int64
	ParentPaymentID string // a repeated deposit's original payment ("" = none)
	Status          string // the provider's payment_status
	PayCurrency     string
	PayAmount       string
	ActuallyPaid    string
	PriceAmount     string
	PriceCurrency   string
	OutcomeAmount   string
	OutcomeCurrency string
	// Verified: the status was read back from the provider's API (not only
	// from a signed notification).
	Verified  bool
	CreatedAt time.Time
	UpdatedAt time.Time
	CheckedAt time.Time // last API poll (zero = never)
	// The operator's decision on an extra payment (one beyond the payment
	// the invoice was credited for): "" = none yet, or one of
	// CryptoExtraPaymentCredited / CryptoExtraPaymentResolved.
	Resolution    string
	ResolvedBy    string
	ResolvedAt    time.Time
	StarsCredited int64 // Stars credited for this payment by the operator
	Note          string
}

// Operator decisions on an extra provider payment.
const (
	CryptoExtraPaymentCredited = "credited" // its Stars were credited once more
	CryptoExtraPaymentResolved = "resolved" // handled without Stars (e.g. refunded)
)

// CryptoProviderPaymentIsExtra reports whether p is an extra payment of
// inv that needs the operator: a finished or partially paid payment on an
// invoice already settled otherwise (credited for another payment, or
// resolved without Stars before p arrived), with no decision yet. Extra
// payments are never credited automatically. The SQL twin is
// postgres.cryptoExtraPaymentSQL.
func CryptoProviderPaymentIsExtra(inv CryptoInvoice, p CryptoProviderPayment) bool {
	if inv.Provider == "" || p.Resolution != "" || p.InvoiceID != inv.ID || !inv.Status.Credited() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(p.Status)) {
	case "finished", "partially_paid":
	default:
		return false
	}
	if inv.StarsCredited > 0 {
		return p.PaymentID != inv.CreditTxHash
	}
	return !inv.CreditedAt.IsZero() && p.CreatedAt.After(inv.CreditedAt)
}

// CryptoProviderPaymentSettle is the operator's decision on an extra
// provider payment. Credit adds the invoice's Stars once more (exactly
// once per payment); otherwise the payment is only marked resolved.
type CryptoProviderPaymentSettle struct {
	Provider    string
	PaymentID   string
	InvoiceID   int64
	Credit      bool
	Actor       string
	Note        string
	Title       string
	Description string
	Date        time.Time
}

// CryptoProviderPaymentSettleResult is the outcome: Settled is false when
// the payment already had a decision (nothing changed).
type CryptoProviderPaymentSettleResult struct {
	Payment  CryptoProviderPayment
	Invoice  CryptoInvoice
	Balance  StarsBalance
	Settled  bool
	Credited bool
}

// CryptoProviderInvoiceState is the provider path's write of an invoice's
// state (never a credit; see CryptoCreditRequest). A credited invoice keeps
// its status; only the payment summary changes then.
type CryptoProviderInvoiceState struct {
	InvoiceID         int64
	Status            CryptoInvoiceStatus
	ProviderPaymentID string
	ProviderStatus    string
	PayCurrency       string
	ActuallyPaid      string
	OutcomeAmount     string
	OutcomeCurrency   string
	UpdatedAt         time.Time
}

// CryptoPayProviderSettings is the admin panel's choice of how app
// checkouts are paid (one row, cryptopay_provider_settings): the server
// wallet, or a hosted provider. The provider's API key and IPN secret are
// stored sealed with the server wallet key (TELESRV_CRYPTOPAY_WALLET_KEY)
// and are never shown, logged or sent back in full.
type CryptoPayProviderSettings struct {
	Provider string // "" or "hotwallet" = the server wallet; CryptoProviderNowPayments
	// NowPayments*: the sealed API key and IPN secret (nil = not set), the
	// wallet key's check digest they were sealed under, their masked hints
	// ("abcd…wxyz") and the sandbox switch.
	NowPaymentsAPIKeySealed    []byte
	NowPaymentsIPNSecretSealed []byte
	NowPaymentsKeyCheck        string
	NowPaymentsAPIKeyHint      string
	NowPaymentsIPNSecretHint   string
	NowPaymentsSandbox         bool
	// NowPaymentsMerchantPaysFee: NOWPayments' network and service fees come
	// out of the payout (false, the default: the buyer pays them on top, the
	// invoice's is_fee_paid_by_user).
	NowPaymentsMerchantPaysFee bool
	// NowPaymentsPayoutCurrency is the account's payout currency (a
	// NOWPayments ticker such as "usdtsol"; "" = the default), used to
	// measure the minimum payment.
	NowPaymentsPayoutCurrency string
	// Version increments on every save (optimistic locking); 0 = never saved.
	Version   int64
	UpdatedBy string
	UpdatedAt time.Time
}

// ErrCryptoProviderPaymentConflict: a provider payment id already belongs
// to another invoice.
var ErrCryptoProviderPaymentConflict = errors.New("the provider payment belongs to another invoice")

// Open reports whether the invoice still waits for (more) payment.
func (inv CryptoInvoice) Open() bool {
	switch inv.Status {
	case CryptoInvoicePending, CryptoInvoiceSeen, CryptoInvoiceUnderpaid, CryptoInvoicePaid:
		return true
	}
	return false
}

// CryptoPaymentStatus is one observed transfer's state.
type CryptoPaymentStatus string

const (
	// CryptoPaymentSeen: in a block, not yet deep enough.
	CryptoPaymentSeen CryptoPaymentStatus = "seen"
	// CryptoPaymentConfirmed: has the invoice's required confirmations.
	CryptoPaymentConfirmed CryptoPaymentStatus = "confirmed"
	// CryptoPaymentDropped: was seen, then left the canonical chain (reorg)
	// and is not (yet) back. It counts for nothing until it is seen again.
	CryptoPaymentDropped CryptoPaymentStatus = "dropped"
	// CryptoPaymentFailed: mined but reverted; never counts.
	CryptoPaymentFailed CryptoPaymentStatus = "failed"
)

// CryptoPayment is one transfer to an invoice address. (InvoiceID, TxHash,
// TxIndex) is unique: TxIndex is the transfer's ordinal among the matching
// transfers inside that transaction (0 for a native transfer), so a re-mined
// transaction keeps its identity even when its log index changes.
type CryptoPayment struct {
	ID            int64
	InvoiceID     int64
	TxHash        string
	TxIndex       int
	LogIndex      int // -1 for a native transfer
	AmountRaw     string
	Height        int64
	BlockHash     string
	Confirmations int64
	Status        CryptoPaymentStatus
	FirstSeenAt   time.Time
	UpdatedAt     time.Time
}

// CryptoInvoiceProgress is the watcher's periodic write of an invoice's
// observed state (never a credit; see CryptoCreditRequest).
type CryptoInvoiceProgress struct {
	InvoiceID    int64
	Status       CryptoInvoiceStatus
	ReceivedRaw  string
	ConfirmedRaw string
	SurplusRaw   string
	PaidAt       time.Time
	UpdatedAt    time.Time
}

// CryptoCreditRequest credits an invoice's Stars through the Stars ledger,
// atomically with marking the invoice credited. A second request for the
// same invoice is a no-op (CryptoCreditResult.Credited=false).
type CryptoCreditRequest struct {
	InvoiceID    int64
	TxHash       string // the transaction that completed the payment; "" for a manual credit
	Actor        string // "watcher" or "admin:<actor>"
	Status       CryptoInvoiceStatus
	ReceivedRaw  string
	ConfirmedRaw string
	SurplusRaw   string
	Late         bool
	Title        string
	Description  string
	Note         string
	Date         time.Time
}

// CryptoCreditResult is the outcome of CryptoCreditRequest.
type CryptoCreditResult struct {
	Invoice  CryptoInvoice
	Balance  StarsBalance
	Credited bool // false when the invoice had already been credited
}

// CryptoResolveRequest marks an invoice handled without a ledger write: the
// surplus of an overpaid invoice was dealt with out of band, or Stars were
// already credited some other way.
type CryptoResolveRequest struct {
	InvoiceID int64
	Actor     string
	Note      string
	Date      time.Time
}

var (
	ErrCryptoInvoiceNotFound = errors.New("crypto invoice not found")
	ErrCryptoInvoiceInvalid  = errors.New("crypto invoice invalid")
	// ErrCryptoInvoiceOwnerGone: the invoice's account was deleted, so there
	// is nobody to credit.
	ErrCryptoInvoiceOwnerGone = errors.New("crypto invoice owner account was deleted")
)

// CryptoPaySettingsOverride is the crypto payment receiver's configuration
// as saved in the admin panel (Economy > Crypto payments; one row,
// cryptopay_settings). It is the only place the receiver is configured: a
// nil field means the built-in default (internal/app/cryptopay). No key
// material is stored here: the receiving key is the server wallet's
// (CryptoHotWallet). The table's old xpub column is no longer read.
type CryptoPaySettingsOverride struct {
	Enabled       *bool
	Chains        *string
	RPCURL        *string
	Confirmations *string
	// ExplorerURL and Tokens: the block explorer per chain and the ERC-20
	// tokens accepted ("chain:SYMBOL:contract:decimals,...").
	ExplorerURL *string
	Tokens      *string
	// Packages and Rates are the Stars packages ("stars:usd,...") and USD
	// rates ("SYMBOL:usd,...").
	Packages *string
	Rates    *string
	// InvoiceTTL, PollInterval and LateWindow are Go durations: how long an
	// invoice stays payable, how often each chain is polled, and how long
	// after expiry a payment is still credited.
	InvoiceTTL   *string
	PollInterval *string
	LateWindow   *string
	// AutoSweepTo / AutoSweepMin: the server wallet moves its funds to
	// AutoSweepTo whenever a chain's native balance reaches AutoSweepMin
	// (whole coins). nil or "" = off.
	AutoSweepTo  *string
	AutoSweepMin *string
	// Version increments on every save (optimistic locking); 0 = never saved.
	Version   int64
	UpdatedBy string
	UpdatedAt time.Time
}

// CryptoDepositAddress is one deposit address that ever had an invoice.
type CryptoDepositAddress struct {
	Chain              string
	KeyID              string
	DerivationIndex    int64
	Address            string
	Invoices           int64
	OpenInvoices       int64
	AddressURLTemplate string
	FirstInvoiceAt     time.Time
	LastInvoiceAt      time.Time
}

// CryptoPendingPayment is an incoming transfer that is seen on chain but not
// yet confirmed deep enough.
type CryptoPendingPayment struct {
	InvoiceID     int64
	Chain         string
	Asset         string
	Decimals      int
	Address       string
	TxHash        string
	AmountRaw     string
	Confirmations int64
	Required      int
	InvoiceStatus CryptoInvoiceStatus
	TxURLTemplate string
	FirstSeenAt   time.Time
}

// CryptoOpenInvoices counts the invoices still payable (pending/underpaid
// before expiry) or with a payment in flight (seen), per chain and key.
type CryptoOpenInvoices struct {
	Chain string
	KeyID string
	Count int64
}

// ErrCryptoPaySettingsConflict: the settings were saved by someone else
// since they were read.
var ErrCryptoPaySettingsConflict = errors.New("crypto payment settings were changed meanwhile; reload and try again")

// CryptoHotWallet is the server-held wallet (internal/app/cryptopay/hotwallet):
// its public key and the recovery phrase sealed with the .env wallet key.
// SealedSeed is never shown, logged or sent; it is opened only to sign a
// withdrawal or for the audited "show recovery phrase".
type CryptoHotWallet struct {
	KeyID      string
	XPub       string
	Account    int
	SealedSeed []byte
	KeyCheck   string
	CreatedBy  string
	CreatedAt  time.Time
}

// ErrCryptoHotWalletExists: the server wallet was already created.
var ErrCryptoHotWalletExists = errors.New("the server crypto wallet already exists")

// CryptoCheckout is one Top Up / gift checkout opened from an app's payment
// form. ID is the random, opaque part of the checkout page URL.
type CryptoCheckout struct {
	ID              string
	UserID          int64
	RecipientUserID int64 // 0 = a top-up for UserID
	Stars           int64
	USDCents        int64
	FormID          int64
	InvoiceID       int64 // the latest crypto invoice created on the page, 0 = none yet
	Invoices        int   // how many invoices the page created
	CreatedAt       time.Time
	ExpiresAt       time.Time
}

// ErrCryptoCheckoutNotFound: unknown or expired checkout.
var ErrCryptoCheckoutNotFound = errors.New("crypto checkout not found")

// CryptoSweep records a withdrawal the server signed itself.
type CryptoSweep struct {
	ID          int64
	Kind        string // "manual" | "auto"
	Actor       string
	Chain       string
	Destination string
	Amounts     string
	Fee         string
	TxHashes    string
	Sent        int
	Failed      int
	CreatedAt   time.Time
}
