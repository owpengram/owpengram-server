package rpc

// Stars bought with crypto from the apps' own "Top Up Balance" and "Gift
// Stars" screens (app/cryptopay, paid through NOWPayments). The store
// options are the Stars packages, priced in USD. payments.getPaymentForm
// opens a checkout (an opaque token bound to the caller, the package and the
// form id) and answers an ordinary payment form whose URL is the server's
// checkout page (/pay/<token>). The order is the card-like one: the page
// hands over the credentials ({"type":"owpengram_crypto","checkout":
// <token>}) at once (no UI), the user presses Pay, and the submit of the
// unpaid checkout answers paymentVerificationNeeded with NOWPayments'
// hosted invoice page. Its return page (/pay/<token>/done) waits for the
// credit and then tells the app it is done (Desktop and iOS: a t.me
// navigation; Web: web_app_open_tg_link); Android closes on the payment
// receipt message (messageActionPaymentSent from @premiumbot,
// cryptoPaymentReceipt). Once paid, payments.sendPaymentForm checks the
// credentials against the caller and the form and answers paymentResult
// with updateStarsBalance; the Stars themselves were already credited
// (which also pushes updateStarsBalance), so a repeated submit changes
// nothing.
//
// Client requirements (payments.paymentForm): a real bot in bot_id and
// provider_id, included in users (Android dereferences it); USD with one
// labeled price; no requested info, shipping or tips; no saved
// credentials. Without crypto payments enabled the options are empty and
// the form answers PAYMENT_UNSUPPORTED.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// CryptoTopupService is crypto payments as the Top Up flow needs them
// (*cryptopay.Service).
type CryptoTopupService interface {
	Enabled() bool
	Testnet() bool
	Packages() []cryptopay.Package
	OpenCheckout(ctx context.Context, req cryptopay.CheckoutRequest) (string, domain.CryptoCheckout, error)
	PaidCheckout(ctx context.Context, token string, userID, formID int64) (cryptopay.CheckoutReceipt, error)
}

// CryptoCredentialsType marks the credentials the checkout page submits.
const CryptoCredentialsType = "owpengram_crypto"

const cryptoTopupCurrency = "USD"

// cryptoTopup is the receiver when it is wired (nil = the dev Stars flow of
// tests and of servers without it).
func (r *Router) cryptoTopup() CryptoTopupService {
	if r == nil || r.deps.CryptoPay == nil {
		return nil
	}
	return r.deps.CryptoPay
}

func cryptoTopupOptions(svc CryptoTopupService) []tg.StarsTopupOption {
	out := []tg.StarsTopupOption{}
	if svc == nil || !svc.Enabled() {
		return out
	}
	for _, p := range svc.Packages() {
		out = append(out, tg.StarsTopupOption{Stars: p.Stars, Currency: cryptoTopupCurrency, Amount: p.USDCents})
	}
	return out
}

func cryptoGiftOptions(svc CryptoTopupService) []tg.StarsGiftOption {
	out := []tg.StarsGiftOption{}
	if svc == nil || !svc.Enabled() {
		return out
	}
	for _, p := range svc.Packages() {
		out = append(out, tg.StarsGiftOption{Stars: p.Stars, Currency: cryptoTopupCurrency, Amount: p.USDCents})
	}
	return out
}

// onPaymentsGetStarsTopupOptions answers the Top Up screen's packages.
func (r *Router) onPaymentsGetStarsTopupOptions(ctx context.Context) ([]tg.StarsTopupOption, error) {
	if _, _, err := r.currentUserID(ctx); err != nil {
		return nil, internalErr()
	}
	if r.monetizationOff() {
		return []tg.StarsTopupOption{}, nil
	}
	if svc := r.cryptoTopup(); svc != nil {
		return cryptoTopupOptions(svc), nil
	}
	return devStarsTopupOptions(), nil
}

// cryptoPackage matches a purpose's stars/currency/amount to a package.
func cryptoPackage(svc CryptoTopupService, stars int64, currency string, amount int64) (cryptopay.Package, error) {
	if svc == nil || !svc.Enabled() {
		return cryptopay.Package{}, paymentUnsupportedErr()
	}
	if stars <= 0 || amount <= 0 || currency == "" {
		return cryptopay.Package{}, starsAmountInvalidErr()
	}
	for _, p := range svc.Packages() {
		if p.Stars == stars && currency == cryptoTopupCurrency && p.USDCents == amount {
			return p, nil
		}
	}
	return cryptopay.Package{}, starsFormAmountMismatchErr()
}

func newPaymentFormID() (int64, error) {
	var b [8]byte
	for {
		if _, err := rand.Read(b[:]); err != nil {
			return 0, err
		}
		if id := int64(binary.LittleEndian.Uint64(b[:]) &^ (1 << 63)); id != 0 {
			return id, nil
		}
	}
}

// cryptoStarsPaymentForm opens a checkout and answers the payment form
// whose URL is the checkout page. recipient is nil for a top-up.
func (r *Router) cryptoStarsPaymentForm(ctx context.Context, userID int64, p cryptopay.Package, recipient *domain.User) (tg.PaymentsPaymentFormClass, error) {
	svc := r.cryptoTopup()
	formID, err := newPaymentFormID()
	if err != nil {
		return nil, internalErr()
	}
	req := cryptopay.CheckoutRequest{UserID: userID, Stars: p.Stars, FormID: formID}
	if recipient != nil {
		req.RecipientUserID = recipient.ID
	}
	token, _, err := svc.OpenCheckout(ctx, req)
	if err != nil {
		if errors.Is(err, cryptopay.ErrDisabled) {
			return nil, paymentUnsupportedErr()
		}
		if errors.Is(err, cryptopay.ErrUnknownPackage) {
			return nil, starsFormAmountMismatchErr()
		}
		if r.log != nil {
			r.log.Warn("crypto top-up: open checkout", zap.Int64("user_id", userID), zap.Error(err))
		}
		return nil, internalErr()
	}
	stars := fmt.Sprintf("%d %s", p.Stars, branding.StarsName())
	payWith := cryptoPayWith(svc)
	title, desc := "Buy "+stars, payWith+". The "+branding.StarsName()+" are added to your balance once the payment is confirmed."
	users := r.domainUsersForIDs(ctx, userID, []int64{domain.PremiumBotUserID})
	if len(users) == 0 {
		users = []domain.User{domain.PremiumBotUser()}
	}
	if recipient != nil {
		title = "Gift " + stars
		desc = payWith + ". The " + branding.StarsName() + " go to " + userDisplayName(*recipient) + " once the payment is confirmed."
		users = append(users, *recipient)
	}
	form := &tg.PaymentsPaymentForm{
		FormID:      formID,
		BotID:       domain.PremiumBotUserID,
		Title:       title,
		Description: desc,
		Invoice: tg.Invoice{
			Test:     svc.Testnet(),
			Currency: cryptoTopupCurrency,
			Prices:   []tg.LabeledPrice{{Label: stars, Amount: p.USDCents}},
		},
		ProviderID: domain.PremiumBotUserID,
		URL:        r.cryptoCheckoutURL(token),
		Users:      r.tgUsersForViewer(userID, users),
	}
	return form, nil
}

// cryptoCheckoutURL is the checkout page of token. It is not on the public
// link host unless nothing else is configured: the apps treat that host as
// their t.me, and Telegram Desktop closes the payment WebView as soon as it
// navigates to such a link (config.cryptoPayCheckoutBaseURL).
func (r *Router) cryptoCheckoutURL(token string) string {
	base := r.cfg.CryptoCheckoutBaseURL
	if base == "" {
		base = r.cfg.PublicBaseURL
	}
	return publicLinkWithBaseURL(base, "pay/"+token)
}

// cryptoPayWith is the form description's first sentence: the ways to pay
// the server offers (cryptopay CheckoutMethods), never a company's name.
func cryptoPayWith(svc CryptoTopupService) string {
	if m, ok := svc.(interface {
		CheckoutMethods() []cryptopay.CheckoutMethod
	}); ok {
		methods := m.CheckoutMethods()
		switch {
		case len(methods) == 1 && methods[0].Hint != "":
			return "Pay with " + strings.ToLower(methods[0].Title) + " (" + methods[0].Hint + ")"
		case len(methods) == 1:
			return "Pay with " + strings.ToLower(methods[0].Title)
		case len(methods) > 1:
			titles := make([]string, 0, len(methods))
			for _, x := range methods {
				titles = append(titles, strings.ToLower(x.Title))
			}
			return "Pay with " + strings.Join(titles, " or ") + ": you choose on the next screen"
		}
	}
	return "Pay with crypto (many coins)"
}

func userDisplayName(u domain.User) string {
	name := strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
	if name == "" && u.Username != "" {
		name = "@" + u.Username
	}
	if name == "" {
		name = "your friend"
	}
	return name
}

// cryptoStarsForm handles getPaymentForm for a top-up or gift purpose.
func (r *Router) cryptoStarsForm(ctx context.Context, userID int64, inv *tg.InputInvoiceStars) (tg.PaymentsPaymentFormClass, bool, error) {
	svc := r.cryptoTopup()
	if svc == nil {
		return nil, false, nil
	}
	if purpose, ok := starsGiftPurpose(inv); ok {
		p, err := cryptoPackage(svc, purpose.Stars, purpose.Currency, purpose.Amount)
		if err != nil {
			return nil, true, err
		}
		recipient, err := r.starsGiftRecipient(ctx, userID, purpose.UserID)
		if err != nil {
			return nil, true, err
		}
		form, err := r.cryptoStarsPaymentForm(ctx, userID, p, &recipient)
		return form, true, err
	}
	if purpose, ok := starsTopupPurpose(inv); ok {
		p, err := cryptoPackage(svc, purpose.Stars, purpose.Currency, purpose.Amount)
		if err != nil {
			return nil, true, err
		}
		form, err := r.cryptoStarsPaymentForm(ctx, userID, p, nil)
		return form, true, err
	}
	return nil, false, nil
}

// cryptoValidateRequestedInfo is validateRequestedInfo for crypto purposes.
func (r *Router) cryptoValidateRequestedInfo(ctx context.Context, userID int64, inv *tg.InputInvoiceStars) (bool, error) {
	svc := r.cryptoTopup()
	if svc == nil {
		return false, nil
	}
	if purpose, ok := starsGiftPurpose(inv); ok {
		if _, err := cryptoPackage(svc, purpose.Stars, purpose.Currency, purpose.Amount); err != nil {
			return true, err
		}
		_, err := r.starsGiftRecipient(ctx, userID, purpose.UserID)
		return true, err
	}
	if purpose, ok := starsTopupPurpose(inv); ok {
		_, err := cryptoPackage(svc, purpose.Stars, purpose.Currency, purpose.Amount)
		return true, err
	}
	return false, nil
}

type cryptoCredentials struct {
	Type     string `json:"type"`
	Checkout string `json:"checkout"`
	// Method is the payment method the buyer chose on the checkout page (a
	// provider id); "" = the server's default (older pages send none).
	Method string `json:"method,omitempty"`
}

// onPaymentsSendPaymentFormDispatch is the registered sendPaymentForm: a
// crypto Top Up / gift form is settled here, everything else is a bot's
// XTR invoice.
func (r *Router) onPaymentsSendPaymentFormDispatch(ctx context.Context, req *tg.PaymentsSendPaymentFormRequest) (tg.PaymentsPaymentResultClass, error) {
	if req != nil && r.cryptoTopup() != nil {
		if inv, ok := req.Invoice.(*tg.InputInvoiceStars); ok && inv != nil {
			if _, gift := starsGiftPurpose(inv); gift {
				return r.sendCryptoStarsForm(ctx, req, inv)
			}
			if _, topup := starsTopupPurpose(inv); topup {
				return r.sendCryptoStarsForm(ctx, req, inv)
			}
		}
	}
	return r.onPaymentsSendBotInvoicePaymentForm(ctx, req)
}

func (r *Router) sendCryptoStarsForm(ctx context.Context, req *tg.PaymentsSendPaymentFormRequest, inv *tg.InputInvoiceStars) (tg.PaymentsPaymentResultClass, error) {
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	if req.FormID == 0 {
		return nil, formIDEmptyErr()
	}
	if _, present := req.GetRequestedInfoID(); present || req.RequestedInfoID != "" {
		return nil, tgerr.New(400, "REQUESTED_INFO_ID_INVALID")
	}
	if _, present := req.GetShippingOptionID(); present || req.ShippingOptionID != "" {
		return nil, tgerr.New(400, "SHIPPING_OPTION_INVALID")
	}
	if _, present := req.GetTipAmount(); present || req.TipAmount != 0 {
		return nil, tgerr.New(400, "TIP_AMOUNT_INVALID")
	}
	creds, ok := req.Credentials.(*tg.InputPaymentCredentials)
	if !ok || creds == nil || creds.Save {
		return nil, tgerr.New(400, "PAYMENT_CREDENTIALS_INVALID")
	}
	var c cryptoCredentials
	if err := json.Unmarshal([]byte(creds.Data.Data), &c); err != nil || c.Type != CryptoCredentialsType || c.Checkout == "" {
		return nil, tgerr.New(400, "PAYMENT_CREDENTIALS_INVALID")
	}
	receipt, err := r.cryptoTopup().PaidCheckout(ctx, c.Checkout, userID, req.FormID)
	paid := err == nil
	if err != nil && !errors.Is(err, cryptopay.ErrCheckoutNotPaid) {
		return nil, tgerr.New(400, "PAYMENT_CREDENTIALS_INVALID")
	}
	// The purpose the app submits must be the checkout's.
	var stars, amount int64
	var currency string
	recipientID := int64(0)
	if purpose, ok := starsGiftPurpose(inv); ok {
		stars, currency, amount = purpose.Stars, purpose.Currency, purpose.Amount
		recipient, err := r.starsGiftRecipientID(ctx, userID, purpose.UserID)
		if err != nil {
			return nil, err
		}
		recipientID = recipient
	} else if purpose, ok := starsTopupPurpose(inv); ok {
		stars, currency, amount = purpose.Stars, purpose.Currency, purpose.Amount
	}
	if stars != receipt.Checkout.Stars || currency != cryptoTopupCurrency || amount != receipt.Checkout.USDCents ||
		recipientID != receipt.Checkout.RecipientUserID {
		return nil, starsFormAmountMismatchErr()
	}
	if !paid {
		return r.cryptoProviderVerification(ctx, c.Checkout, c.Method, userID)
	}
	balance := int64(0)
	if r.deps.Stars != nil {
		if b, err := r.deps.Stars.GetBalance(ctx, userID); err == nil {
			balance = b.Balance
		}
	}
	return &tg.PaymentsPaymentResult{Updates: starsBalanceUpdates(balance, r.clock.Now().Unix())}, nil
}

// cryptoProviderCheckout is the hosted-provider side of payments
// (*cryptopay.Service): CheckoutProvider is the default method ("" = no
// provider takes payments), CheckoutInvoice opens a method's invoice.
type cryptoProviderCheckout interface {
	CheckoutProvider() string
	CheckoutInvoice(ctx context.Context, token, coinKey string) (domain.CryptoInvoice, error)
}

// cryptoProviderVerification answers the submit of a checkout not paid yet.
// The form's own page only hands over the credentials (at once, or after
// the buyer chose how to pay when the server offers several methods): the
// buyer pays after pressing Pay, on the chosen provider's hosted page, which
// every app opens as the payment's verification page
// (payments.paymentVerificationNeeded) and closes when it is done (see
// checkout's done page and cryptoPaymentReceipt). While no provider takes
// payments an unpaid submit fails.
func (r *Router) cryptoProviderVerification(ctx context.Context, token, method string, userID int64) (tg.PaymentsPaymentResultClass, error) {
	p, ok := r.cryptoTopup().(cryptoProviderCheckout)
	if !ok || p.CheckoutProvider() == "" {
		return nil, tgerr.New(400, "PAYMENT_FAILED")
	}
	if method = strings.TrimSpace(method); method == "" {
		method = p.CheckoutProvider()
	}
	inv, err := p.CheckoutInvoice(ctx, token, method)
	if err != nil {
		if errors.Is(err, cryptopay.ErrMethodUnavailable) || errors.Is(err, cryptopay.ErrUnknownCoin) {
			// The method was switched off after the page offered it. The
			// apps print an unknown error's text, so it says what to do.
			return nil, tgerr.New(400, "PAYMENT_METHOD_NOT_AVAILABLE_CLOSE_AND_TRY_AGAIN")
		}
		if errors.Is(err, cryptopay.ErrBelowProviderMinimum) {
			// NOWPayments refused the price. The apps print an unknown
			// error's text, so it says what to do.
			return nil, tgerr.New(400, "PAYMENT_BELOW_MINIMUM_CHOOSE_BIGGER_PACKAGE")
		}
		if errors.Is(err, cryptopay.ErrCheckoutPackageGone) {
			return nil, starsFormAmountMismatchErr()
		}
		if r.log != nil {
			r.log.Warn("crypto top-up: provider invoice for the payment form", zap.Int64("user_id", userID), zap.String("method", method), zap.Error(err))
		}
		return nil, tgerr.New(400, "PAYMENT_FAILED")
	}
	if inv.Status.Credited() {
		balance := int64(0)
		if r.deps.Stars != nil {
			if b, err := r.deps.Stars.GetBalance(ctx, userID); err == nil {
				balance = b.Balance
			}
		}
		return &tg.PaymentsPaymentResult{Updates: starsBalanceUpdates(balance, r.clock.Now().Unix())}, nil
	}
	if !strings.HasPrefix(inv.ProviderURL, "https://") {
		return nil, tgerr.New(400, "PAYMENT_FAILED")
	}
	return &tg.PaymentsPaymentVerificationNeeded{URL: inv.ProviderURL}, nil
}

// starsGiftRecipientID resolves a gift recipient without the availability
// checks (the gift was already paid; a block since then does not undo it).
func (r *Router) starsGiftRecipientID(ctx context.Context, buyerUserID int64, input tg.InputUserClass) (int64, error) {
	if inputUserIsEmpty(input) || r.deps.Users == nil {
		return 0, userIDInvalidErr()
	}
	u, found, err := r.userFromInput(ctx, buyerUserID, input)
	if err != nil {
		return 0, internalErr()
	}
	if !found || u.ID <= 0 {
		return 0, userIDInvalidErr()
	}
	return u.ID, nil
}

// CryptoInvoiceChanged implements cryptopay.Notifier (nothing to push).
func (r *Router) CryptoInvoiceChanged(context.Context, domain.CryptoInvoice) {}

// CryptoInvoiceCredited implements cryptopay.Notifier: the credited
// account's apps learn the new balance at once (updateStarsBalance).
func (r *Router) CryptoInvoiceCredited(ctx context.Context, inv domain.CryptoInvoice) {
	target := inv.UserID
	if inv.RecipientUserID > 0 {
		target = inv.RecipientUserID
	}
	if r == nil || target <= 0 || r.deps.Stars == nil {
		return
	}
	bal, err := r.deps.Stars.GetBalance(ctx, target)
	if err != nil {
		if r.log != nil {
			r.log.Warn("crypto top-up: balance after credit", zap.Int64("user_id", target), zap.Error(err))
		}
		return
	}
	r.pushUserUpdates(ctx, target, starsBalanceUpdates(bal.Balance, r.clock.Now().Unix()))
	if inv.Provider != "" {
		r.cryptoPaymentReceipt(ctx, inv)
	}
}

// cryptoPaymentReceipt posts the buyer's payment receipt into the chat with
// @premiumbot (the payment form's bot) once a hosted-provider checkout is
// credited: messageActionPaymentSent in the buyer's box. That is what an
// app waiting on the provider's page (payments.paymentVerificationNeeded)
// takes as "paid": Android closes the page with "Stars acquired" when it
// arrives. One receipt per invoice and provider payment (the random id is
// derived from both, so a repeated notification replays it).
func (r *Router) cryptoPaymentReceipt(ctx context.Context, inv domain.CryptoInvoice) {
	if r.deps.Messages == nil || inv.UserID <= 0 || inv.USDCents <= 0 {
		return
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("crypto-payment-receipt:%d:%s", inv.ID, inv.CreditTxHash)))
	randomID := int64(binary.BigEndian.Uint64(sum[:8]) &^ (1 << 63))
	if randomID == 0 {
		randomID = 1
	}
	charge := fmt.Sprintf("crypto-%d", inv.ID)
	stars := fmt.Sprintf("%d %s", inv.Stars, branding.StarsName())
	_, err := r.deps.Messages.SendPrivateText(ctx, inv.UserID, domain.SendPrivateTextRequest{
		SenderUserID:    inv.UserID,
		RecipientUserID: domain.PremiumBotUserID,
		RandomID:        randomID,
		Date:            int(r.clock.Now().Unix()),
		Media: &domain.MessageMedia{Kind: domain.MessageMediaKindService, ServiceAction: &domain.MessageServiceAction{
			Kind: domain.MessageServiceActionPayment,
			Payment: &domain.MessagePaymentAction{Currency: cryptoTopupCurrency, TotalAmount: inv.USDCents, ChargeID: charge,
				ProviderChargeID: inv.CreditTxHash, Title: "Buy " + stars},
		}},
	})
	if err != nil && r.log != nil {
		r.log.Warn("crypto top-up: payment receipt message", zap.Int64("invoice_id", inv.ID), zap.Int64("user_id", inv.UserID), zap.Error(err))
	}
}
