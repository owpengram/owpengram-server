package cryptopay

// App checkouts: the apps' own "Top Up Balance" / gift Stars screens ask the
// server for a payment form (payments.getPaymentForm); the form's URL opens
// the server's checkout page (/pay/<token>), where the user picks a coin and
// pays an ordinary invoice of this receiver. The token is 32 random bytes:
// the only thing in the URL. The server stores only its SHA-256 together
// with the buyer, the recipient, the package, the payment form id and an
// expiry, so a token is bound to one user's one form and dies with the
// checkout; the page never learns who the user is. When the invoice is
// credited the page hands the token back to the app as the payment form's
// credentials, and payments.sendPaymentForm checks it against the caller
// and the form.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"telesrv/internal/domain"
)

const (
	// CheckoutTTL is how long an opened checkout page works before an
	// invoice is created on it.
	CheckoutTTL = time.Hour
	// checkoutKeepAfterInvoice keeps the checkout (and its receipt) usable
	// this long after its latest invoice expires (late payments).
	checkoutKeepAfterInvoice = 72 * time.Hour
	// MaxCheckoutInvoices bounds the invoices (coin choices) of one checkout.
	MaxCheckoutInvoices = 5
	checkoutTokenBytes  = 32
)

// ErrCheckoutPackageGone: the package of the checkout is no longer offered.
var ErrCheckoutPackageGone = errors.New("this Stars package is no longer offered: close the page and choose again")

// CheckoutID is the stored id of a checkout token (hex SHA-256). Anything
// that is not a well-formed token maps to "".
func CheckoutID(token string) string {
	token = strings.TrimSpace(token)
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != checkoutTokenBytes {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// CheckoutRequest opens a checkout.
type CheckoutRequest struct {
	UserID          int64
	RecipientUserID int64 // 0 = a top-up for UserID
	Stars           int64
	FormID          int64
}

// OpenCheckout stores a new checkout for one of the configured packages and
// returns its token (for the page URL).
func (s *Service) OpenCheckout(ctx context.Context, req CheckoutRequest) (string, domain.CryptoCheckout, error) {
	if !s.Enabled() {
		return "", domain.CryptoCheckout{}, ErrDisabled
	}
	if req.UserID <= 0 || req.RecipientUserID < 0 || req.FormID == 0 {
		return "", domain.CryptoCheckout{}, domain.ErrCryptoInvoiceInvalid
	}
	p, ok := s.checkoutPkg(req.Stars)
	if !ok {
		return "", domain.CryptoCheckout{}, ErrUnknownPackage
	}
	raw := make([]byte, checkoutTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", domain.CryptoCheckout{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	recipient := req.RecipientUserID
	if recipient == req.UserID {
		recipient = 0
	}
	now := s.now().UTC()
	c := domain.CryptoCheckout{ID: CheckoutID(token), UserID: req.UserID, RecipientUserID: recipient, Stars: p.Stars, USDCents: p.USDCents,
		FormID: req.FormID, CreatedAt: now, ExpiresAt: now.Add(CheckoutTTL)}
	if err := s.store.CreateCheckout(ctx, c); err != nil {
		return "", domain.CryptoCheckout{}, err
	}
	return token, c, nil
}

// checkoutByToken loads a checkout; expired ones are not found unless
// anyAge.
func (s *Service) checkoutByToken(ctx context.Context, token string, anyAge bool) (domain.CryptoCheckout, error) {
	id := CheckoutID(token)
	if id == "" || s == nil || s.store == nil {
		return domain.CryptoCheckout{}, domain.ErrCryptoCheckoutNotFound
	}
	c, ok, err := s.store.GetCheckout(ctx, id)
	if err != nil {
		return domain.CryptoCheckout{}, err
	}
	if !ok || (!anyAge && !s.now().Before(c.ExpiresAt)) {
		return domain.CryptoCheckout{}, domain.ErrCryptoCheckoutNotFound
	}
	return c, nil
}

// Checkout loads an open (not expired) checkout by token.
func (s *Service) Checkout(ctx context.Context, token string) (domain.CryptoCheckout, error) {
	return s.checkoutByToken(ctx, token, false)
}

// CheckoutInvoices lists the invoices the checkout created, oldest first.
func (s *Service) CheckoutInvoices(ctx context.Context, c domain.CryptoCheckout) ([]domain.CryptoInvoice, error) {
	return s.store.ListCheckoutInvoices(ctx, c.ID)
}

func invoiceOpen(inv domain.CryptoInvoice, now time.Time) bool {
	switch inv.Status {
	case domain.CryptoInvoicePending:
		return now.Before(inv.ExpiresAt)
	case domain.CryptoInvoiceSeen, domain.CryptoInvoiceUnderpaid, domain.CryptoInvoicePaid:
		return true
	}
	return false
}

// CheckoutCurrent is the invoice the page shows: a credited one first, else
// the latest; ok=false before the first coin was chosen.
func CheckoutCurrent(invs []domain.CryptoInvoice) (domain.CryptoInvoice, bool) {
	for _, inv := range invs {
		if inv.Status.Credited() {
			return inv, true
		}
	}
	if len(invs) == 0 {
		return domain.CryptoInvoice{}, false
	}
	return invs[len(invs)-1], true
}

// CheckoutInvoice returns the checkout's invoice in coinKey: the credited
// one if any (nothing more to pay), an open one in that coin, or a new one.
func (s *Service) CheckoutInvoice(ctx context.Context, token, coinKey string) (domain.CryptoInvoice, error) {
	if !s.Enabled() {
		return domain.CryptoInvoice{}, ErrDisabled
	}
	c, err := s.Checkout(ctx, token)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	invs, err := s.CheckoutInvoices(ctx, c)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	now := s.now()
	for _, inv := range invs {
		if inv.Status.Credited() {
			return inv, nil
		}
	}
	if rt := s.npActive(); rt != nil {
		if coinKey != CheckoutCoinNowPayments {
			return domain.CryptoInvoice{}, ErrUnknownCoin
		}
		return s.npCheckoutInvoice(ctx, rt, token, c, invs)
	}
	for i := len(invs) - 1; i >= 0; i-- {
		inv := invs[i]
		if invoiceAsset(inv).Key() == coinKey && invoiceOpen(inv, now) {
			return inv, nil
		}
	}
	if len(invs) >= MaxCheckoutInvoices {
		return domain.CryptoInvoice{}, ErrTooManyOpenInvoices
	}
	if p, ok := s.checkoutPkg(c.Stars); !ok || p.USDCents != c.USDCents {
		return domain.CryptoInvoice{}, ErrCheckoutPackageGone
	}
	inv, err := s.CreateInvoiceFor(ctx, InvoiceRequest{UserID: c.UserID, RecipientUserID: c.RecipientUserID, Stars: c.Stars,
		CoinKey: coinKey, CheckoutID: c.ID})
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	if _, err := s.store.AttachCheckoutInvoice(ctx, c.ID, inv.ID, inv.ExpiresAt.Add(checkoutKeepAfterInvoice), MaxCheckoutInvoices); err != nil {
		return domain.CryptoInvoice{}, err
	}
	return inv, nil
}

// CheckoutReceipt is a paid checkout, for payments.sendPaymentForm.
type CheckoutReceipt struct {
	Checkout domain.CryptoCheckout
	Invoice  domain.CryptoInvoice
}

// ErrCheckoutNotPaid: the checkout has no credited invoice (yet).
var ErrCheckoutNotPaid = errors.New("the crypto payment has not been credited yet")

// PaidCheckout checks the credentials an app submits for its payment form:
// the token must belong to userID's form formID and have a credited
// invoice. It works after the checkout page expired (a late receipt).
func (s *Service) PaidCheckout(ctx context.Context, token string, userID, formID int64) (CheckoutReceipt, error) {
	c, err := s.checkoutByToken(ctx, token, true)
	if err != nil {
		return CheckoutReceipt{}, err
	}
	if c.UserID != userID || c.FormID != formID {
		return CheckoutReceipt{}, domain.ErrCryptoCheckoutNotFound
	}
	invs, err := s.CheckoutInvoices(ctx, c)
	if err != nil {
		return CheckoutReceipt{}, err
	}
	for _, inv := range invs {
		if inv.Status.Credited() && inv.StarsCredited > 0 {
			return CheckoutReceipt{Checkout: c, Invoice: inv}, nil
		}
	}
	return CheckoutReceipt{Checkout: c}, ErrCheckoutNotPaid
}

// CheckoutCheckNow runs a watcher pass for the checkout's current invoice
// (the page's "I have paid" button) and returns it.
func (s *Service) CheckoutCheckNow(ctx context.Context, token string) (domain.CryptoInvoice, error) {
	c, err := s.Checkout(ctx, token)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	invs, err := s.CheckoutInvoices(ctx, c)
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	cur, ok := CheckoutCurrent(invs)
	if !ok {
		return domain.CryptoInvoice{}, domain.ErrCryptoInvoiceNotFound
	}
	if cur.Status.Credited() {
		return cur, nil
	}
	return s.CheckNow(ctx, cur.ID)
}
