package bots

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// @premiumbot's "Buy Stars" with crypto (app/cryptopay, paid through
// NOWPayments): Stars page → package → an invoice message whose button
// opens NOWPayments' page (the buyer picks the coin there). The packages are
// the apps' list (Packages: NOWPayments' minimum payment applied), and a
// package tap opens a checkout with its NOWPayments invoice (the apps' path:
// same crediting by IPN and poller, once per invoice). A second tap on the
// same package reuses the open invoice. The invoice message is kept up to
// date through the CryptoInvoiceChanged/Credited notifier calls; taps on the
// package page edit the menu in place like every other page, the invoice is
// a separate message, so the menu stays usable.
//
// Invoices of the removed server wallet (Provider "") still render: credited
// ones as paid, the others as closed.
const (
	premiumCBCrypto        = premiumCBPrefix + "cp"
	premiumCBCryptoPackage = premiumCBCrypto + ":p:" // + stars
	// premiumCBCryptoCoin: the coin buttons of the removed server wallet
	// (old messages); a tap shows the current packages.
	premiumCBCryptoCoin  = premiumCBCrypto + ":c:" // + stars ":" coin key
	premiumCBCryptoCheck = premiumCBCrypto + ":k:" // + invoice id
)

// cryptoPaySource is @premiumbot's view of crypto payments
// (app/cryptopay.Service satisfies it as-is). Wired post-construction via
// SetCryptoPay, for the same construction-order reason as premiumSource.
type cryptoPaySource interface {
	Enabled() bool
	Testnet() bool
	// The checkouts' side: their coin label, their packages, and a checkout
	// with its NOWPayments invoice.
	CoinsLabel() string
	Packages() []cryptopay.Package
	OpenCheckout(ctx context.Context, req cryptopay.CheckoutRequest) (string, domain.CryptoCheckout, error)
	CheckoutInvoice(ctx context.Context, token, coinKey string) (domain.CryptoInvoice, error)
	Invoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error)
	View(ctx context.Context, inv domain.CryptoInvoice) (cryptopay.InvoiceView, error)
	SetInvoiceMessage(ctx context.Context, id int64, messageID int) error
	CheckNow(ctx context.Context, id int64) (domain.CryptoInvoice, error)
}

// SetCryptoPay wires crypto payments. While they are off the bot is exactly
// as it is without them.
func (s *Service) SetCryptoPay(cp cryptoPaySource) {
	if s == nil {
		return
	}
	s.cryptoPay = cp
}

// cryptoPackages are the packages on sale.
func (s *Service) cryptoPackages() []cryptopay.Package {
	return s.cryptoPay.Packages()
}

func (s *Service) cryptoPayOpen() bool {
	return s.cryptoPay != nil && s.cryptoPay.Enabled() && len(s.cryptoPackages()) > 0
}

const cryptoTestnetNote = "🧪 Test mode: these are test payments with no real value."

// ---------------------------------------------------------------------------
// Menu pages
// ---------------------------------------------------------------------------

func (s *Service) premiumCryptoPackagesPage() botReply {
	var t premiumText
	t.bold("⭐ Buy " + premiumStarsShort())
	if !s.cryptoPayOpen() {
		t.plain("\n\nBuying " + branding.StarsName() + " is not available right now.")
		return t.reply(premiumKeyboard(premiumBackRow(premiumCBStars)))
	}
	t.plain("\n\nPay with crypto: " + s.cryptoCoinsLabel() + ". Choose a package:")
	if s.cryptoPay.Testnet() {
		t.plain("\n\n")
		t.italic(cryptoTestnetNote)
	}
	premiumTermsNote(&t, branding.StarsName()+" terms", s.starsTermsURL)
	pkgs := s.cryptoPackages()
	rows := make([][]domain.MarkupButton, 0, len(pkgs)+1)
	for _, p := range pkgs {
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton(
			fmt.Sprintf("⭐ %d %s · %s", p.Stars, premiumStarsShort(), p.USD()),
			premiumCBCryptoPackage+strconv.FormatInt(p.Stars, 10),
		)})
	}
	rows = append(rows, premiumBackRow(premiumCBStars))
	return t.reply(premiumKeyboard(rows...))
}

func (s *Service) cryptoPackage(stars int64) (cryptopay.Package, bool) {
	for _, p := range s.cryptoPackages() {
		if p.Stars == stars {
			return p, true
		}
	}
	return cryptopay.Package{}, false
}

func (s *Service) cryptoCoinsLabel() string {
	if s.cryptoPay != nil {
		if label := s.cryptoPay.CoinsLabel(); label != "" {
			return label
		}
	}
	return "many coins"
}

// cryptoMethod is the payment method the bot's invoices use: the server's
// default one (the first enabled provider), NOWPayments' id when the
// source cannot say.
func (s *Service) cryptoMethod() string {
	if m, ok := s.cryptoPay.(interface{ CheckoutProvider() string }); ok {
		if id := m.CheckoutProvider(); id != "" {
			return id
		}
	}
	return cryptopay.CheckoutCoinNowPayments
}

// onPremiumCryptoCallback handles the package page and the package tap that
// posts an invoice. Runs under the @premiumbot reply lock.
func (s *Service) onPremiumCryptoCallback(ctx context.Context, query domain.BotCallbackQuery, data string) (domain.BotCallbackAnswer, botReply, bool) {
	switch {
	case data == premiumCBCrypto:
		return domain.BotCallbackAnswer{}, s.premiumCryptoPackagesPage(), true
	case strings.HasPrefix(data, premiumCBCryptoPackage):
		stars, _ := strconv.ParseInt(strings.TrimPrefix(data, premiumCBCryptoPackage), 10, 64)
		answer, page := s.onPremiumCryptoProviderTap(ctx, query, stars)
		return answer, page, page.Text != ""
	case strings.HasPrefix(data, premiumCBCryptoCoin):
		// A coin button of the removed server wallet.
		return domain.BotCallbackAnswer{Message: "This choice is no longer available. Here are the current packages."}, s.premiumCryptoPackagesPage(), true
	}
	return domain.BotCallbackAnswer{}, botReply{}, false
}

// premiumNPKey / premiumNPCheckout: @premiumbot's open NOWPayments checkout
// of one user and package.
type premiumNPKey struct {
	userID, stars, usdCents int64
}

type premiumNPCheckout struct {
	token  string
	opened time.Time
}

// premiumNPReuseFor is how long a checkout is remembered for reuse: the
// lifetime of a NOWPayments invoice. Its invoice is reused only while it is
// still open and unpaid (an expired checkout simply opens a new one).
const premiumNPReuseFor = 24 * time.Hour

// onPremiumCryptoProviderTap posts the NOWPayments invoice of the tapped
// package as a new message (reusing the user's open one for it). A
// non-empty page is shown in the menu message (the choice went stale).
func (s *Service) onPremiumCryptoProviderTap(ctx context.Context, query domain.BotCallbackQuery, stars int64) (domain.BotCallbackAnswer, botReply) {
	stale := domain.BotCallbackAnswer{Message: "This package is no longer available. Here are the current ones."}
	if !s.cryptoPayOpen() {
		return domain.BotCallbackAnswer{Message: "Buying " + premiumStarsShort() + " is not available right now."}, s.premiumCryptoPackagesPage()
	}
	p, ok := s.cryptoPackage(stars)
	if !ok {
		return stale, s.premiumCryptoPackagesPage()
	}
	inv, err := s.cryptoProviderInvoice(ctx, query.UserID, p)
	switch {
	case err == nil:
	case errors.Is(err, cryptopay.ErrUnknownPackage), errors.Is(err, cryptopay.ErrCheckoutPackageGone):
		return stale, s.premiumCryptoPackagesPage()
	case errors.Is(err, cryptopay.ErrBelowProviderMinimum):
		return domain.BotCallbackAnswer{Message: "This package costs less than the smallest payment the payment service accepts. Please choose a bigger one.", Alert: true}, botReply{}
	case errors.Is(err, cryptopay.ErrTooManyOpenInvoices):
		return domain.BotCallbackAnswer{Message: fmt.Sprintf("You already have %d unpaid invoices. Pay one or wait until it expires.", cryptopay.MaxOpenInvoicesPerUser), Alert: true}, botReply{}
	case errors.Is(err, cryptopay.ErrProviderUnavailable):
		return domain.BotCallbackAnswer{Message: "The payment service is not reachable right now. Please try again in a minute."}, botReply{}
	default:
		s.log.Warn("premium bot: NOWPayments invoice", zap.Int64("user_id", query.UserID), zap.Int64("stars", p.Stars), zap.Error(err))
		return domain.BotCallbackAnswer{Message: "Could not create the invoice right now. Please try again later."}, botReply{}
	}
	if !strings.HasPrefix(inv.ProviderURL, "https://") {
		s.log.Warn("premium bot: NOWPayments invoice without its page", zap.Int64("invoice_id", inv.ID))
		return domain.BotCallbackAnswer{Message: "Could not create the invoice right now. Please try again later."}, botReply{}
	}
	view, err := s.cryptoPay.View(ctx, inv)
	if err != nil {
		s.log.Warn("premium bot: NOWPayments invoice view", zap.Int64("invoice_id", inv.ID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: "Could not create the invoice right now. Please try again later."}, botReply{}
	}
	res, ok := s.sendServiceBotReplyResult(ctx, domain.PremiumBotUserID, query.UserID, s.cryptoInvoiceReply(view))
	if !ok {
		return domain.BotCallbackAnswer{Message: "Could not send the invoice right now. Please try again later."}, botReply{}
	}
	if err := s.cryptoPay.SetInvoiceMessage(ctx, inv.ID, res.SenderMessage.ID); err != nil {
		s.log.Warn("premium bot: remember NOWPayments invoice message", zap.Int64("invoice_id", inv.ID), zap.Error(err))
	}
	return domain.BotCallbackAnswer{Message: premiumInvoiceSentText}, botReply{}
}

// cryptoProviderInvoice is the user's open NOWPayments invoice for p, or a
// new checkout and its invoice (the apps' path, so crediting is the same).
func (s *Service) cryptoProviderInvoice(ctx context.Context, userID int64, p cryptopay.Package) (domain.CryptoInvoice, error) {
	key := premiumNPKey{userID: userID, stars: p.Stars, usdCents: p.USDCents}
	now := s.now()
	s.cryptoNPMu.Lock()
	prev, ok := s.cryptoNPCheckouts[key]
	s.cryptoNPMu.Unlock()
	if ok && now.Sub(prev.opened) < premiumNPReuseFor {
		// The checkout's open invoice, or a new one on it once the last
		// was paid or expired.
		inv, err := s.cryptoPay.CheckoutInvoice(ctx, prev.token, s.cryptoMethod())
		if err == nil && (inv.Status == domain.CryptoInvoicePending || inv.Status == domain.CryptoInvoiceSeen) {
			return inv, nil
		}
	}
	formID, err := premiumNPFormID()
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	token, _, err := s.cryptoPay.OpenCheckout(ctx, cryptopay.CheckoutRequest{UserID: userID, Stars: p.Stars, FormID: formID})
	if err != nil {
		return domain.CryptoInvoice{}, err
	}
	s.cryptoNPMu.Lock()
	if s.cryptoNPCheckouts == nil {
		s.cryptoNPCheckouts = map[premiumNPKey]premiumNPCheckout{}
	}
	for k, c := range s.cryptoNPCheckouts {
		if now.Sub(c.opened) >= premiumNPReuseFor {
			delete(s.cryptoNPCheckouts, k)
		}
	}
	s.cryptoNPCheckouts[key] = premiumNPCheckout{token: token, opened: now}
	s.cryptoNPMu.Unlock()
	return s.cryptoPay.CheckoutInvoice(ctx, token, s.cryptoMethod())
}

// premiumNPFormID is the form id a bot checkout is bound to (no app
// payment form exists for it; any non-zero id).
func premiumNPFormID() (int64, error) {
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

// ---------------------------------------------------------------------------
// The invoice message
// ---------------------------------------------------------------------------

func cryptoShortHash(h string) string {
	if len(h) <= 18 {
		return h
	}
	return h[:10] + "…" + h[len(h)-6:]
}

// cryptoInvoiceReply renders the invoice message: caption and buttons.
func (s *Service) cryptoInvoiceReply(v cryptopay.InvoiceView) botReply {
	if v.Invoice.Provider != "" {
		return s.cryptoProviderInvoiceReply(v)
	}
	return s.cryptoLegacyInvoiceReply(v)
}

// cryptoLegacyInvoiceReply renders an invoice of the removed server wallet:
// paid (credited) or closed. Nothing watches its address any more.
func (s *Service) cryptoLegacyInvoiceReply(v cryptopay.InvoiceView) botReply {
	inv := v.Invoice
	stars := premiumStarsShort()
	var t premiumText
	t.bold(fmt.Sprintf("🧾 Invoice #%d", inv.ID))
	t.plain(fmt.Sprintf("\n⭐ %d %s for %s\n\n", inv.Stars, stars, v.USD))
	if inv.Status.Credited() {
		t.plain(fmt.Sprintf("✅ %d %s credited", inv.StarsCredited, stars))
		if inv.StarsCredited == 0 {
			t.plain(" (settled by the operator)")
		}
		if v.Received != "" && v.Received != "0" {
			t.plain(fmt.Sprintf(" for %s %s", v.Received, inv.Asset))
		}
		t.plain(".")
		if v.Surplus != "" && inv.Status == domain.CryptoInvoiceOverpaid {
			t.plain(fmt.Sprintf("\n\nYou sent %s %s more than needed. The extra is recorded; contact support to get it back.", v.Surplus, inv.Asset))
		}
	} else {
		t.plain("⌛ This invoice is closed: its payment address is no longer used, do not send anything to it. If you already paid, contact support.")
	}
	if v.TxHash != "" {
		t.plain("\nTx: ")
		t.code(cryptoShortHash(v.TxHash))
	}
	if v.TxURL == "" {
		return t.reply(nil)
	}
	return t.reply(premiumKeyboard([]domain.MarkupButton{{Type: domain.MarkupButtonURL, Text: "🔍 View transaction", URL: v.TxURL}}))
}

// cryptoProviderInvoiceReply renders a NOWPayments invoice: the price and
// a button to NOWPayments' page (the buyer picks the coin there).
func (s *Service) cryptoProviderInvoiceReply(v cryptopay.InvoiceView) botReply {
	inv := v.Invoice
	stars := premiumStarsShort()
	now := s.now()
	var t premiumText
	t.bold(fmt.Sprintf("🧾 Invoice #%d", inv.ID))
	if inv.ProviderSandbox {
		t.plain(" · ")
		t.bold("🧪 TEST PAYMENT")
	}
	t.plain(fmt.Sprintf("\n⭐ %d %s for %s\n\n", inv.Stars, stars, v.USD))
	expired := inv.Status == domain.CryptoInvoiceExpired || (inv.Status == domain.CryptoInvoicePending && !now.Before(inv.ExpiresAt))
	payable := inv.Status == domain.CryptoInvoicePending && !expired && strings.HasPrefix(inv.ProviderURL, "https://")
	switch {
	case expired:
		t.plain("⌛ This invoice expired. If you already paid, it is still credited once the payment is confirmed. Otherwise create a new invoice.")
	case inv.Status == domain.CryptoInvoicePending:
		t.plain("Pay on the payment page with " + s.cryptoCoinsLabel() + ". The " + stars + " are added once the payment is confirmed.\n\n")
		t.plain("⏳ Waiting for payment until " + inv.ExpiresAt.UTC().Format("Jan 2, 15:04") + " UTC.")
	case inv.Status == domain.CryptoInvoiceSeen:
		t.plain("👀 Payment received, waiting for its confirmation.")
	case inv.Status == domain.CryptoInvoiceUnderpaid || inv.Status == domain.CryptoInvoicePaid:
		t.plain("⚠️ This payment needs a manual check. It will be credited or you will be contacted.")
	case inv.Status.Credited():
		t.plain(fmt.Sprintf("✅ %d %s credited", inv.StarsCredited, stars))
		if inv.StarsCredited == 0 {
			t.plain(" (settled by the operator)")
		}
		t.plain(".")
	}
	if inv.Status == domain.CryptoInvoiceSeen && inv.PayCurrency != "" {
		t.plain("\nPaid in " + strings.ToUpper(inv.PayCurrency) + ".")
	}
	var rows [][]domain.MarkupButton
	if payable {
		rows = append(rows, []domain.MarkupButton{{Type: domain.MarkupButtonURL, Text: "💳 Pay " + v.USD, URL: inv.ProviderURL}})
	}
	if !expired && (inv.Status == domain.CryptoInvoicePending || inv.Status == domain.CryptoInvoiceSeen) {
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton("🔄 Check payment", premiumCBCryptoCheck+strconv.FormatInt(inv.ID, 10))})
	}
	if len(rows) == 0 {
		return t.reply(nil)
	}
	return t.reply(premiumKeyboard(rows...))
}

// cryptoPaidText is what a credited invoice was paid with, for messages:
// the USD price of a NOWPayments invoice, or "0.0029 ETH" (the removed
// server wallet).
func cryptoPaidText(v cryptopay.InvoiceView) string {
	if v.Invoice.Provider != "" || v.Received == "" || v.Received == "0" {
		return v.USD
	}
	return v.Received + " " + v.Invoice.Asset
}

// cryptoCheckAnswer is the toast for a "Check payment" tap.
func cryptoCheckAnswer(v cryptopay.InvoiceView) string {
	if v.Legacy() && !v.Invoice.Status.Credited() {
		return "This invoice is closed."
	}
	switch v.Invoice.Status {
	case domain.CryptoInvoicePending:
		return "No payment yet. It shows up here shortly after you pay on the payment page."
	case domain.CryptoInvoiceSeen:
		return "Payment received, waiting for its confirmation."
	case domain.CryptoInvoiceUnderpaid, domain.CryptoInvoicePaid:
		return "This payment needs a manual check. It will be credited or you will be contacted."
	case domain.CryptoInvoiceCredited, domain.CryptoInvoiceOverpaid:
		return "✅ Paid and credited."
	case domain.CryptoInvoiceExpired:
		return "This invoice expired."
	}
	return ""
}

// onPremiumCryptoCheck answers "Check payment". It checks the payment
// BEFORE taking the reply lock: the check may notify (and edit this very
// message) on the calling goroutine, which takes the same lock.
func (s *Service) onPremiumCryptoCheck(ctx context.Context, query domain.BotCallbackQuery) (domain.BotCallbackAnswer, bool, error) {
	userID := query.UserID
	if allowed, retryAfter := s.allowPremiumMenu(ctx, userID); !allowed {
		return domain.BotCallbackAnswer{Message: verifyFloodText(retryAfter)}, true, nil
	}
	if s.cryptoPay == nil || !s.cryptoPay.Enabled() {
		return domain.BotCallbackAnswer{Message: "Crypto payments are not available right now."}, true, nil
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(string(query.Data), premiumCBCryptoCheck), 10, 64)
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	inv, found, err := s.cryptoPay.Invoice(sendCtx, id)
	if err != nil || !found || inv.UserID != userID {
		return domain.BotCallbackAnswer{Message: "This invoice is no longer available."}, true, nil
	}
	if inv, err = s.cryptoPay.CheckNow(sendCtx, id); err != nil {
		return domain.BotCallbackAnswer{Message: "Could not check the payment right now. Please try again later."}, true, nil
	}
	view, err := s.cryptoPay.View(sendCtx, inv)
	if err != nil {
		return domain.BotCallbackAnswer{Message: "Could not check the payment right now. Please try again later."}, true, nil
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
	mu.Lock()
	defer mu.Unlock()
	s.editCryptoInvoiceMessage(sendCtx, userID, query.MessageID, s.cryptoInvoiceReply(view))
	return domain.BotCallbackAnswer{Message: cryptoCheckAnswer(view)}, true, nil
}

// editCryptoInvoiceMessage edits the invoice message's text and buttons
// (keeping the QR photo of an old server-wallet invoice). Unlike
// editServiceBotMenu it accepts a media message and has no age limit (late
// payments update day-old invoices).
func (s *Service) editCryptoInvoiceMessage(ctx context.Context, userID int64, msgID int, page botReply) bool {
	if s.messages == nil || msgID <= 0 || page.Text == "" {
		return false
	}
	botUserID := domain.PremiumBotUserID
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: userID}
	list, err := s.messages.GetByIDs(ctx, botUserID, []int{msgID})
	if err != nil {
		return false
	}
	var current domain.Message
	for _, m := range list.Messages {
		if m.ID == msgID {
			current = m
		}
	}
	if current.ID == 0 || current.Peer != peer || current.From.ID != botUserID {
		return false
	}
	markup := page.ReplyMarkup
	if err := domain.ValidateReplyMarkup(markup); err != nil {
		s.log.Error("premium bot: invalid crypto invoice markup", zap.Int64("user_id", userID), zap.Error(err))
		markup = nil
	}
	if markup.IsZero() {
		markup = nil
	}
	entities := serviceBotReplyEntities(page.Text, page.Entities)
	if current.Body == page.Text && equalMenuEntities(current.Entities, entities) && equalMarkup(current.ReplyMarkup, markup) {
		return true
	}
	_, err = s.messages.EditMessage(ctx, domain.EditMessageRequest{
		OwnerUserID:    botUserID,
		Peer:           peer,
		ID:             msgID,
		Message:        page.Text,
		Entities:       entities,
		EditDate:       int(s.now().Unix()),
		HideEdited:     true,
		SetReplyMarkup: true,
		ReplyMarkup:    markup,
	})
	if err == nil || errors.Is(err, domain.ErrMessageNotModified) {
		return true
	}
	s.log.Warn("premium bot: edit crypto invoice", zap.Int64("user_id", userID), zap.Int("msg_id", msgID), zap.Error(err))
	return false
}

func equalMarkup(a, b *domain.MessageReplyMarkup) bool {
	if a.IsZero() && b.IsZero() {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return fmt.Sprintf("%+v", *a) == fmt.Sprintf("%+v", *b)
}

// ---------------------------------------------------------------------------
// cryptopay.Notifier
// ---------------------------------------------------------------------------

var _ cryptopay.Notifier = (*Service)(nil)

// CryptoInvoiceChanged implements cryptopay.Notifier: the invoice message is
// edited to the new status.
func (s *Service) CryptoInvoiceChanged(ctx context.Context, inv domain.CryptoInvoice) {
	if s == nil || s.cryptoPay == nil || inv.UserID <= 0 || inv.BotMessageID <= 0 {
		return
	}
	view, err := s.cryptoPay.View(ctx, inv)
	if err != nil {
		return
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, inv.UserID)
	mu.Lock()
	defer mu.Unlock()
	s.editCryptoInvoiceMessage(ctx, inv.UserID, inv.BotMessageID, s.cryptoInvoiceReply(view))
}

// CryptoInvoiceCredited implements cryptopay.Notifier: the invoice message
// shows the credit, and a new message notifies the user (an edit alone does
// not notify).
func (s *Service) CryptoInvoiceCredited(ctx context.Context, inv domain.CryptoInvoice) {
	if s == nil || s.cryptoPay == nil || inv.UserID <= 0 {
		return
	}
	view, err := s.cryptoPay.View(ctx, inv)
	if err != nil {
		return
	}
	if inv.RecipientUserID > 0 && inv.RecipientUserID != inv.UserID {
		s.cryptoGiftCredited(ctx, inv, view)
		return
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, inv.UserID)
	mu.Lock()
	defer mu.Unlock()
	if inv.BotMessageID > 0 {
		s.editCryptoInvoiceMessage(ctx, inv.UserID, inv.BotMessageID, s.cryptoInvoiceReply(view))
	}
	var t premiumText
	t.bold(fmt.Sprintf("✅ %d %s credited", inv.StarsCredited, premiumStarsShort()))
	t.plain(fmt.Sprintf("\n\nYour payment for invoice #%d (%s) is confirmed.", inv.ID, cryptoPaidText(view)))
	if inv.Late {
		t.plain(" It arrived after the invoice expired and was credited anyway.")
	}
	if inv.Status == domain.CryptoInvoiceOverpaid && view.Surplus != "" {
		t.plain(fmt.Sprintf(" You sent %s %s more than needed; the extra is recorded, contact support to get it back.", view.Surplus, inv.Asset))
	}
	if src, ok := s.stars.(starsBalanceSource); ok {
		if bal, err := src.GetBalance(ctx, inv.UserID); err == nil {
			t.plain("\n\nBalance: ")
			t.bold(strconv.FormatInt(bal.Balance, 10))
			t.plain(" " + branding.StarsName() + ".")
		}
	}
	s.sendServiceBotReply(ctx, domain.PremiumBotUserID, inv.UserID, t.reply(nil))
}

// cryptoGiftCredited tells the buyer of a Stars gift (bought in the app's
// Gift Stars screen) that it went through, and the recipient what arrived.
func (s *Service) cryptoGiftCredited(ctx context.Context, inv domain.CryptoInvoice, view cryptopay.InvoiceView) {
	stars := premiumStarsShort()
	buyer := func() {
		mu := s.serviceBotReplyLock(domain.PremiumBotUserID, inv.UserID)
		mu.Lock()
		defer mu.Unlock()
		var t premiumText
		t.bold(fmt.Sprintf("🎁 %d %s sent", inv.StarsCredited, stars))
		t.plain(fmt.Sprintf("\n\nYour payment for invoice #%d (%s) is confirmed and %s received the gift.",
			inv.ID, cryptoPaidText(view), s.cryptoUserLabel(ctx, inv.RecipientUserID, "your friend")))
		if inv.Status == domain.CryptoInvoiceOverpaid && view.Surplus != "" {
			t.plain(fmt.Sprintf(" You sent %s %s more than needed; the extra is recorded, contact support to get it back.", view.Surplus, inv.Asset))
		}
		s.sendServiceBotReply(ctx, domain.PremiumBotUserID, inv.UserID, t.reply(nil))
	}
	if inv.UserID > 0 {
		buyer()
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, inv.RecipientUserID)
	mu.Lock()
	defer mu.Unlock()
	var t premiumText
	t.bold(fmt.Sprintf("🎁 You received %d %s", inv.StarsCredited, stars))
	t.plain("\n\nA gift from " + s.cryptoUserLabel(ctx, inv.UserID, "a friend") + ".")
	if src, ok := s.stars.(starsBalanceSource); ok {
		if bal, err := src.GetBalance(ctx, inv.RecipientUserID); err == nil {
			t.plain("\n\nBalance: ")
			t.bold(strconv.FormatInt(bal.Balance, 10))
			t.plain(" " + branding.StarsName() + ".")
		}
	}
	s.sendServiceBotReply(ctx, domain.PremiumBotUserID, inv.RecipientUserID, t.reply(nil))
}

// cryptoUserLabel is a user's name for a bot message.
func (s *Service) cryptoUserLabel(ctx context.Context, userID int64, fallback string) string {
	if userID <= 0 || s.users == nil {
		return fallback
	}
	u, found, err := s.users.ByID(ctx, userID)
	if err != nil || !found || u.Deleted {
		return fallback
	}
	name := strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
	if name == "" && u.Username != "" {
		name = "@" + u.Username
	}
	if name == "" {
		return fallback
	}
	return name
}
