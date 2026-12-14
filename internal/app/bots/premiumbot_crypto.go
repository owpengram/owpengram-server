package bots

import (
	"context"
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

// @premiumbot's "Buy Stars" with crypto (app/cryptopay): Stars page →
// package → coin → an invoice message (QR photo + caption) that the watcher
// keeps up to date through the CryptoInvoiceChanged/Credited notifier calls.
// Taps on the package and coin pages edit the menu in place like every other
// page; the invoice is a separate message, so the menu stays usable.
const (
	premiumCBCrypto        = premiumCBPrefix + "cp"
	premiumCBCryptoPackage = premiumCBCrypto + ":p:" // + stars
	premiumCBCryptoCoin    = premiumCBCrypto + ":c:" // + stars ":" coin key
	premiumCBCryptoCheck   = premiumCBCrypto + ":k:" // + invoice id
)

// cryptoPaySource is @premiumbot's view of the crypto payment receiver
// (app/cryptopay.Service satisfies it as-is). Wired post-construction via
// SetCryptoPay, for the same construction-order reason as premiumSource.
type cryptoPaySource interface {
	Enabled() bool
	Testnet() bool
	// WalletPackages: the packages Quote/CreateInvoice sell (the server
	// wallet's coins, never NOWPayments).
	WalletPackages() []cryptopay.Package
	Coins() []cryptopay.Coin
	InvoiceTTL() time.Duration
	Quote(ctx context.Context, stars int64, coinKey string) (cryptopay.Quote, error)
	CreateInvoice(ctx context.Context, userID, stars int64, coinKey string) (domain.CryptoInvoice, error)
	Invoice(ctx context.Context, id int64) (domain.CryptoInvoice, bool, error)
	View(ctx context.Context, inv domain.CryptoInvoice) (cryptopay.InvoiceView, error)
	SetInvoiceMessage(ctx context.Context, id int64, messageID int) error
	CheckNow(ctx context.Context, id int64) (domain.CryptoInvoice, error)
}

// cryptoPhotoCreator stores the invoice's QR code as a message photo
// (app/files.Service satisfies it as-is).
type cryptoPhotoCreator interface {
	CreatePhotoFromBytes(ctx context.Context, data []byte) (domain.Photo, error)
}

// SetCryptoPay wires the crypto payment receiver (and the photo store for the
// invoice QR codes; nil sends text-only invoices). A disabled receiver leaves
// the bot exactly as it is without one.
func (s *Service) SetCryptoPay(cp cryptoPaySource, photos cryptoPhotoCreator) {
	if s == nil {
		return
	}
	s.cryptoPay = cp
	s.cryptoPhotos = photos
}

func (s *Service) cryptoPayOpen() bool {
	return s.cryptoPay != nil && s.cryptoPay.Enabled() && len(s.cryptoPay.WalletPackages()) > 0 && len(s.cryptoPay.Coins()) > 0
}

const cryptoTestnetNote = "🧪 Testnet: pay with test coins only. They have no real value."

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
	t.plain("\n\nPay with crypto from any wallet. Choose a package:")
	if s.cryptoPay.Testnet() {
		t.plain("\n\n")
		t.italic(cryptoTestnetNote)
	}
	rows := make([][]domain.MarkupButton, 0, len(s.cryptoPay.WalletPackages())+1)
	for _, p := range s.cryptoPay.WalletPackages() {
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton(
			fmt.Sprintf("⭐ %d %s · %s", p.Stars, premiumStarsShort(), p.USD()),
			premiumCBCryptoPackage+strconv.FormatInt(p.Stars, 10),
		)})
	}
	rows = append(rows, premiumBackRow(premiumCBStars))
	return t.reply(premiumKeyboard(rows...))
}

func (s *Service) cryptoPackage(stars int64) (cryptopay.Package, bool) {
	for _, p := range s.cryptoPay.WalletPackages() {
		if p.Stars == stars {
			return p, true
		}
	}
	return cryptopay.Package{}, false
}

func (s *Service) premiumCryptoCoinsPage(ctx context.Context, stars int64) (botReply, bool) {
	if !s.cryptoPayOpen() {
		return s.premiumCryptoPackagesPage(), false
	}
	p, ok := s.cryptoPackage(stars)
	if !ok {
		return s.premiumCryptoPackagesPage(), false
	}
	var t premiumText
	t.bold(fmt.Sprintf("⭐ %d %s · %s", p.Stars, premiumStarsShort(), p.USD()))
	t.plain("\n\nChoose the coin to pay with:\n")
	rows := make([][]domain.MarkupButton, 0, len(s.cryptoPay.Coins())+1)
	for _, c := range s.cryptoPay.Coins() {
		label := c.Label()
		if c.Chain.Testnet {
			label += " (testnet)"
		}
		if q, err := s.cryptoPay.Quote(ctx, p.Stars, c.Asset.Key()); err == nil {
			t.plain("\n• " + label + " — ")
			t.bold(q.Amount() + " " + c.Asset.Symbol)
		}
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton(
			"💳 "+label, premiumCBCryptoCoin+strconv.FormatInt(p.Stars, 10)+":"+c.Asset.Key(),
		)})
	}
	t.plain(fmt.Sprintf("\n\nThe amount is fixed for %s once the invoice is created.", cryptoDuration(s.cryptoPay.InvoiceTTL())))
	rows = append(rows, premiumBackRow(premiumCBCrypto))
	return t.reply(premiumKeyboard(rows...)), true
}

func cryptoDuration(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		if d == time.Hour {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", d/time.Hour)
	default:
		return fmt.Sprintf("%d minutes", int(d.Round(time.Minute)/time.Minute))
	}
}

// onPremiumCryptoCallback handles the package and coin pages and the coin
// tap that creates an invoice. Runs under the @premiumbot reply lock.
func (s *Service) onPremiumCryptoCallback(ctx context.Context, query domain.BotCallbackQuery, data string) (domain.BotCallbackAnswer, botReply, bool) {
	switch {
	case data == premiumCBCrypto:
		return domain.BotCallbackAnswer{}, s.premiumCryptoPackagesPage(), true
	case strings.HasPrefix(data, premiumCBCryptoPackage):
		stars, _ := strconv.ParseInt(strings.TrimPrefix(data, premiumCBCryptoPackage), 10, 64)
		page, ok := s.premiumCryptoCoinsPage(ctx, stars)
		if !ok {
			return domain.BotCallbackAnswer{Message: "This package is no longer available. Here are the current ones."}, page, true
		}
		return domain.BotCallbackAnswer{}, page, true
	case strings.HasPrefix(data, premiumCBCryptoCoin):
		answer, page := s.onPremiumCryptoCoinTap(ctx, query, strings.TrimPrefix(data, premiumCBCryptoCoin))
		return answer, page, page.Text != ""
	}
	return domain.BotCallbackAnswer{}, botReply{}, false
}

// onPremiumCryptoCoinTap creates the invoice and posts it as a new message.
// A non-empty page is shown in the menu message (the choice went stale).
func (s *Service) onPremiumCryptoCoinTap(ctx context.Context, query domain.BotCallbackQuery, arg string) (domain.BotCallbackAnswer, botReply) {
	if !s.cryptoPayOpen() {
		return domain.BotCallbackAnswer{Message: "Buying " + premiumStarsShort() + " is not available right now."}, s.premiumCryptoPackagesPage()
	}
	starsArg, coinKey, _ := strings.Cut(arg, ":")
	stars, _ := strconv.ParseInt(starsArg, 10, 64)
	inv, err := s.cryptoPay.CreateInvoice(ctx, query.UserID, stars, coinKey)
	switch {
	case err == nil:
	case errors.Is(err, cryptopay.ErrUnknownPackage):
		return domain.BotCallbackAnswer{Message: "This package is no longer available. Here are the current ones."}, s.premiumCryptoPackagesPage()
	case errors.Is(err, cryptopay.ErrUnknownCoin):
		page, _ := s.premiumCryptoCoinsPage(ctx, stars)
		return domain.BotCallbackAnswer{Message: "This coin is no longer available. Here are the current ones."}, page
	case errors.Is(err, cryptopay.ErrTooManyOpenInvoices):
		return domain.BotCallbackAnswer{Message: fmt.Sprintf("You already have %d unpaid invoices. Pay one or wait until it expires.", cryptopay.MaxOpenInvoicesPerUser), Alert: true}, botReply{}
	case errors.Is(err, cryptopay.ErrChainUnavailable):
		return domain.BotCallbackAnswer{Message: "The payment network is not reachable right now. Please try again in a minute."}, botReply{}
	default:
		s.log.Warn("premium bot: create crypto invoice", zap.Int64("user_id", query.UserID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: "Could not create the invoice right now. Please try again later."}, botReply{}
	}
	view, err := s.cryptoPay.View(ctx, inv)
	if err != nil {
		s.log.Warn("premium bot: crypto invoice view", zap.Int64("invoice_id", inv.ID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: "Could not create the invoice right now. Please try again later."}, botReply{}
	}
	reply := s.cryptoInvoiceReply(view)
	reply.Media = s.cryptoInvoiceQR(ctx, view)
	res, ok := s.sendServiceBotReplyResult(ctx, domain.PremiumBotUserID, query.UserID, reply)
	if !ok && reply.Media != nil {
		reply.Media = nil
		res, ok = s.sendServiceBotReplyResult(ctx, domain.PremiumBotUserID, query.UserID, reply)
	}
	if !ok {
		return domain.BotCallbackAnswer{Message: "Could not send the invoice right now. Please try again later."}, botReply{}
	}
	if err := s.cryptoPay.SetInvoiceMessage(ctx, inv.ID, res.SenderMessage.ID); err != nil {
		s.log.Warn("premium bot: remember crypto invoice message", zap.Int64("invoice_id", inv.ID), zap.Error(err))
	}
	return domain.BotCallbackAnswer{Message: premiumInvoiceSentText}, botReply{}
}

func (s *Service) cryptoInvoiceQR(ctx context.Context, view cryptopay.InvoiceView) *domain.MessageMedia {
	if s.cryptoPhotos == nil || view.PaymentURI == "" {
		return nil
	}
	data, err := cryptopay.QRCodeJPEG(view.PaymentURI)
	if err != nil {
		s.log.Warn("premium bot: crypto invoice QR", zap.Int64("invoice_id", view.Invoice.ID), zap.Error(err))
		return nil
	}
	photo, err := s.cryptoPhotos.CreatePhotoFromBytes(ctx, data)
	if err != nil {
		s.log.Warn("premium bot: store crypto invoice QR", zap.Int64("invoice_id", view.Invoice.ID), zap.Error(err))
		return nil
	}
	return &domain.MessageMedia{Kind: domain.MessageMediaKindPhoto, Photo: &photo}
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
	inv := v.Invoice
	stars := premiumStarsShort()
	now := s.now()
	var t premiumText
	t.bold(fmt.Sprintf("🧾 Invoice #%d", inv.ID))
	if v.Testnet {
		t.plain(" · ")
		t.bold("🧪 TESTNET")
	}
	t.plain(fmt.Sprintf("\n⭐ %d %s for %s\n\n", inv.Stars, stars, v.USD))

	open := inv.Open() && inv.Status != domain.CryptoInvoicePaid
	if open {
		if v.Remaining != "" {
			t.plain("Send the remaining:\n")
			t.code(v.Remaining + " " + inv.Asset)
		} else {
			t.plain("Send exactly:\n")
			t.code(v.Amount + " " + inv.Asset)
		}
		t.plain("\nto this " + v.ChainName + " address:\n")
		t.code(inv.Address)
		t.plain("\n\n")
		t.italic(fmt.Sprintf("Send only %s on %s — other coins or networks will be lost.", inv.Asset, v.ChainName))
		if v.Testnet {
			t.plain("\n")
			t.italic(cryptoTestnetNote)
		}
		t.plain("\n\n")
	}

	switch inv.Status {
	case domain.CryptoInvoicePending:
		left := inv.ExpiresAt.Sub(now)
		if left < time.Minute {
			left = time.Minute
		}
		t.plain("⏳ Waiting for payment. Pay within ")
		t.bold(cryptoDuration(left.Round(time.Minute)))
		t.plain(" (until " + inv.ExpiresAt.UTC().Format("15:04") + " UTC).")
	case domain.CryptoInvoiceUnderpaid:
		t.plain(fmt.Sprintf("⚠️ Received %s of %s %s. Send the rest to the same address before %s UTC.",
			v.Received, v.Amount, inv.Asset, inv.ExpiresAt.UTC().Format("15:04")))
	case domain.CryptoInvoiceSeen:
		t.plain(fmt.Sprintf("👀 Payment seen, waiting for %d confirmations (%d/%d).", v.Required, v.Confirmations, v.Required))
	case domain.CryptoInvoicePaid:
		t.plain(fmt.Sprintf("✅ Payment of %s %s confirmed. Crediting your %s…", v.Received, inv.Asset, stars))
	case domain.CryptoInvoiceCredited, domain.CryptoInvoiceOverpaid:
		t.plain(fmt.Sprintf("✅ %d %s credited", inv.StarsCredited, stars))
		if inv.StarsCredited == 0 {
			t.plain(" (settled by the operator)")
		}
		t.plain(fmt.Sprintf(" for %s %s.", v.Received, inv.Asset))
		if v.Surplus != "" && inv.Status == domain.CryptoInvoiceOverpaid {
			t.plain(fmt.Sprintf("\n\nYou sent %s %s more than needed. The extra is recorded; contact support to get it back.", v.Surplus, inv.Asset))
		}
	case domain.CryptoInvoiceExpired:
		t.plain("⌛ This invoice expired. If you already sent the payment, it will still be credited once it confirms. Otherwise create a new invoice.")
	}
	if v.TxHash != "" {
		t.plain("\nTx: ")
		t.code(cryptoShortHash(v.TxHash))
	}

	var rows [][]domain.MarkupButton
	if open {
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton("🔄 Check payment", premiumCBCryptoCheck+strconv.FormatInt(inv.ID, 10))})
		if v.PaymentURI != "" && domain.IsPaymentURI(v.PaymentURI) {
			rows = append(rows, []domain.MarkupButton{{Type: domain.MarkupButtonURL, Text: "👛 Open in wallet", URL: v.PaymentURI}})
		}
		copyRow := []domain.MarkupButton{{Type: domain.MarkupButtonCopy, Text: "📋 Copy address", CopyText: inv.Address}}
		amount := v.Amount
		if v.Remaining != "" {
			amount = v.Remaining
		}
		copyRow = append(copyRow, domain.MarkupButton{Type: domain.MarkupButtonCopy, Text: "📋 Copy amount", CopyText: amount})
		rows = append(rows, copyRow)
	} else if inv.Status == domain.CryptoInvoicePaid {
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton("🔄 Check payment", premiumCBCryptoCheck+strconv.FormatInt(inv.ID, 10))})
	}
	if v.TxURL != "" {
		rows = append(rows, []domain.MarkupButton{{Type: domain.MarkupButtonURL, Text: "🔍 View transaction", URL: v.TxURL}})
	}
	if len(rows) == 0 {
		return t.reply(nil)
	}
	return t.reply(premiumKeyboard(rows...))
}

// cryptoCheckAnswer is the toast for a "Check payment" tap.
func cryptoCheckAnswer(v cryptopay.InvoiceView) string {
	switch v.Invoice.Status {
	case domain.CryptoInvoicePending:
		return "No payment yet. It shows up here a few seconds after it is included in a block."
	case domain.CryptoInvoiceUnderpaid:
		return "Received " + v.Received + " " + v.Invoice.Asset + " so far. Please send the rest."
	case domain.CryptoInvoiceSeen:
		return fmt.Sprintf("Payment seen: %d/%d confirmations.", v.Confirmations, v.Required)
	case domain.CryptoInvoicePaid:
		return "Payment confirmed. Crediting…"
	case domain.CryptoInvoiceCredited, domain.CryptoInvoiceOverpaid:
		return "✅ Paid and credited."
	case domain.CryptoInvoiceExpired:
		return "This invoice expired."
	}
	return ""
}

// onPremiumCryptoCheck answers "Check payment". It runs a watcher pass
// BEFORE taking the reply lock: the pass may notify (and edit this very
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

// editCryptoInvoiceMessage edits the invoice message's caption and buttons,
// keeping its QR photo. Unlike editServiceBotMenu it accepts a media message
// and has no age limit (late payments update day-old invoices).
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
	t.plain(fmt.Sprintf("\n\nYour payment for invoice #%d (%s %s) is confirmed.", inv.ID, view.Received, inv.Asset))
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
		t.plain(fmt.Sprintf("\n\nYour payment for invoice #%d (%s %s) is confirmed and %s received the gift.",
			inv.ID, view.Received, inv.Asset, s.cryptoUserLabel(ctx, inv.RecipientUserID, "your friend")))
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
