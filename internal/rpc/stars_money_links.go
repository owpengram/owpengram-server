package rpc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/owpengram/owpengram-td/tg"
	"github.com/owpengram/owpengram-td/tgerr"
	"github.com/owpengram/owpengram-td/tlprofile"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// Bot API wave 3 "money", phase 1: createInvoiceLink and inputInvoiceSlug.
//
// Flow, as on Telegram: the bot creates a link (https://<host>/$<slug>), the
// user's client resolves it with payments.getPaymentForm(inputInvoiceSlug),
// which issues a one-shot form; payments.sendStarsForm asks the bot
// (pre_checkout_query), then debits the payer's Stars, credits the bot wallet
// as pending, posts messageActionPaymentSent in the payer's chat with the bot
// and delivers message.successful_payment to the bot.

type starsInvoiceLinksProvider interface {
	StarsInvoiceLinks() store.StarsInvoiceLinks
}

func (r *Router) starsInvoiceLinks() store.StarsInvoiceLinks {
	if r == nil || r.deps.Bots == nil {
		return nil
	}
	if direct, ok := r.deps.Bots.(store.StarsInvoiceLinks); ok {
		return direct
	}
	if p, ok := r.deps.Bots.(starsInvoiceLinksProvider); ok {
		return p.StarsInvoiceLinks()
	}
	return nil
}

// newStarsSlug returns a random link slug in the alphabet clients accept for
// /$slug and /invoice/slug links ([A-Za-z0-9_-]).
func newStarsSlug() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// BotAPICreateInvoiceLink implements createInvoiceLink for XTR invoices.
func (r *Router) BotAPICreateInvoiceLink(ctx context.Context, botID int64, link domain.BotInvoiceLink) (string, error) {
	if r == nil || botID <= 0 || r.deps.Users == nil {
		return "", errors.New("BOT_INVALID")
	}
	links := r.starsInvoiceLinks()
	if links == nil {
		return "", notImplementedErr()
	}
	bot, found, err := r.deps.Users.ByID(ctx, botID, botID)
	if err != nil {
		return "", err
	}
	if !found || !bot.Bot {
		return "", errors.New("BOT_INVALID")
	}
	link.BotUserID = botID
	link.Title = strings.TrimSpace(link.Title)
	if link.Title == "" || utf8.RuneCountInString(link.Title) > domain.BotInvoiceMaxTitle {
		return "", errors.New("TITLE_INVALID")
	}
	if utf8.RuneCountInString(link.Description) > domain.BotInvoiceMaxDescription {
		return "", errors.New("DESCRIPTION_INVALID")
	}
	if len(link.Payload) > domain.BotInvoiceLinkMaxPayload {
		return "", errors.New("PAYLOAD_INVALID")
	}
	switch link.SubscriptionPeriod {
	case 0:
		if link.Amount <= 0 || link.Amount > domain.BotInvoiceLinkMaxAmount {
			return "", errors.New("INVOICE_AMOUNT_INVALID")
		}
	case domain.StarsSubscriptionPeriod:
		if link.Amount <= 0 || link.Amount > domain.StarsSubscriptionMaxAmount {
			return "", errors.New("INVOICE_AMOUNT_INVALID")
		}
	default:
		return "", errors.New("SUBSCRIPTION_PERIOD_INVALID")
	}
	if link.PhotoURL != "" {
		parsed, err := url.Parse(link.PhotoURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || len(link.PhotoURL) > 2048 {
			return "", errors.New("PHOTO_URL_INVALID")
		}
	}
	if link.PhotoSize < 0 || link.PhotoWidth < 0 || link.PhotoHeight < 0 {
		return "", errors.New("PHOTO_URL_INVALID")
	}
	link.Date = int(r.clock.Now().Unix())
	for attempt := 0; attempt < 3; attempt++ {
		slug, err := newStarsSlug()
		if err != nil {
			return "", internalErr()
		}
		link.Slug = slug
		stored, err := links.CreateBotInvoiceLink(ctx, link)
		if errors.Is(err, domain.ErrBotInvoiceSettled) {
			continue
		}
		if errors.Is(err, domain.ErrBotInvoiceInvalid) {
			return "", errors.New("INVOICE_INVALID")
		}
		if err != nil {
			return "", err
		}
		return r.publicLink("$" + stored.Slug), nil
	}
	return "", internalErr()
}

// starsInvoiceSlugLink resolves an inputInvoiceSlug to its link and bot.
func (r *Router) starsInvoiceSlugLink(ctx context.Context, viewerID int64, slug string) (store.StarsInvoiceLinks, domain.BotInvoiceLink, domain.User, error) {
	links := r.starsInvoiceLinks()
	if links == nil {
		return nil, domain.BotInvoiceLink{}, domain.User{}, notImplementedErr()
	}
	link, found, err := links.BotInvoiceLinkBySlug(ctx, strings.TrimSpace(slug))
	if err != nil {
		return nil, domain.BotInvoiceLink{}, domain.User{}, internalErr()
	}
	if !found {
		return nil, domain.BotInvoiceLink{}, domain.User{}, tgerr.New(400, "INVOICE_INVALID")
	}
	bot, found, err := r.deps.Users.ByID(ctx, viewerID, link.BotUserID)
	if err != nil {
		return nil, domain.BotInvoiceLink{}, domain.User{}, internalErr()
	}
	if !found || bot.Deleted || !bot.Bot {
		return nil, domain.BotInvoiceLink{}, domain.User{}, tgerr.New(400, "INVOICE_INVALID")
	}
	return links, link, bot, nil
}

func tgInvoiceLinkPhoto(link domain.BotInvoiceLink) tg.WebDocumentClass {
	if link.PhotoURL == "" {
		return nil
	}
	doc := &tg.WebDocumentNoProxy{URL: link.PhotoURL, Size: link.PhotoSize, MimeType: "image/jpeg"}
	if link.PhotoWidth > 0 && link.PhotoHeight > 0 {
		doc.Attributes = []tg.DocumentAttributeClass{&tg.DocumentAttributeImageSize{W: link.PhotoWidth, H: link.PhotoHeight}}
	} else {
		doc.Attributes = []tg.DocumentAttributeClass{}
	}
	return doc
}

// starsInvoiceSlugForm answers payments.getPaymentForm(inputInvoiceSlug) with
// a fresh one-shot paymentFormStars.
func (r *Router) starsInvoiceSlugForm(ctx context.Context, viewerID int64, inv *tg.InputInvoiceSlug) (tg.PaymentsPaymentFormClass, error) {
	links, link, bot, err := r.starsInvoiceSlugLink(ctx, viewerID, inv.Slug)
	if err != nil {
		return nil, err
	}
	if link.IsSubscription() {
		if err := r.checkNoActiveLinkSubscription(ctx, viewerID, link); err != nil {
			return nil, err
		}
	}
	formID := randomNonZeroInt64()
	if formID < 0 {
		formID = -formID
	}
	if formID <= 0 {
		formID = 1
	}
	now := int(r.clock.Now().Unix())
	if err := links.CreateStarsPaymentForm(ctx, domain.StarsPaymentForm{
		FormID: formID, UserID: viewerID, Kind: domain.StarsFormInvoiceLink, LinkID: link.ID,
		Amount: link.Amount, Period: link.SubscriptionPeriod, Date: now,
	}); err != nil {
		return nil, internalErr()
	}
	invoice := tg.Invoice{
		Currency: domain.PremiumCurrencyStars,
		Prices:   []tg.LabeledPrice{{Label: link.Title, Amount: link.Amount}},
		TermsURL: r.cfg.StarsTermsURL,
	}
	if link.IsSubscription() {
		invoice.SetSubscriptionPeriod(link.SubscriptionPeriod)
	}
	form := &tg.PaymentsPaymentFormStars{
		FormID:      formID,
		BotID:       link.BotUserID,
		Title:       link.Title,
		Description: withPaidOnlyNote(link.Description, r.botPaymentPaidOnlyNote(ctx, viewerID, link.Amount)),
		Invoice:     invoice,
		Users:       tgUsersForViewer(viewerID, []domain.User{bot}),
	}
	if photo := tgInvoiceLinkPhoto(link); photo != nil {
		form.SetPhoto(photo)
	}
	return form, nil
}

// sendStarsInvoiceSlugForm settles payments.sendStarsForm(inputInvoiceSlug).
func (r *Router) sendStarsInvoiceSlugForm(ctx context.Context, userID, formID int64, inv *tg.InputInvoiceSlug) (tg.PaymentsPaymentResultClass, error) {
	links, link, _, err := r.starsInvoiceSlugLink(ctx, userID, inv.Slug)
	if err != nil {
		return nil, err
	}
	form, found, err := links.StarsPaymentForm(ctx, formID)
	if err != nil {
		return nil, internalErr()
	}
	if !found || form.UserID != userID || form.Kind != domain.StarsFormInvoiceLink || form.LinkID != link.ID {
		return nil, tgerr.New(400, "PAYMENT_FORM_INVALID")
	}
	if form.ChargeID == "" {
		if int(r.clock.Now().Unix()) > form.Date+domain.StarsPaymentFormTTL {
			return nil, tgerr.New(400, "FORM_EXPIRED")
		}
		if link.IsSubscription() {
			if err := r.checkNoActiveLinkSubscription(ctx, userID, link); err != nil {
				return nil, err
			}
		}
		// The bot answers pre_checkout_query before anything moves; a
		// replayed, already settled form is not asked again.
		if err := r.runPreCheckout(ctx, link.BotUserID, userID, domain.PremiumCurrencyStars, form.Amount, link.Payload); err != nil {
			return nil, err
		}
	}
	if r.deps.Stars != nil {
		// Apply the configured starting grant before checkout, as the other
		// Stars purchases do.
		if _, err := r.deps.Stars.GetBalance(ctx, userID); err != nil {
			return nil, starsErr(err)
		}
	}
	sent, _, err := links.PayBotInvoiceLinkForm(ctx, formID, userID, int(r.clock.Now().Unix()))
	if err != nil {
		r.notifyStarsPaidOnly(ctx, userID, err)
		return nil, starsFormErr(err)
	}
	r.notifyBotAPIUpdate(link.BotUserID)
	updates := r.withStarsBalanceUpdate(ctx, userID, tgPrivateSendResultUpdates(sent, 0, false, nil, nil)) // money-screens
	return &tg.PaymentsPaymentResult{Updates: updates}, nil
}

// starsFormErr maps the store's form and charge errors to Telegram's.
func starsFormErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrStarsPaymentFormInvalid), errors.Is(err, domain.ErrStarsInvoiceLinkNotFound):
		return tgerr.New(400, "PAYMENT_FORM_INVALID")
	case errors.Is(err, domain.ErrStarsPaymentFormExpired):
		return tgerr.New(400, "FORM_EXPIRED")
	case errors.Is(err, domain.ErrBotInvoiceSettled):
		return tgerr.New(400, "INVOICE_ALREADY_PAID")
	case errors.Is(err, domain.ErrStarsSubscriptionActive):
		return tgerr.New(400, "SUBSCRIPTION_ALREADY_ACTIVE")
	default:
		return starsErr(err)
	}
}

// refundStarsCharge refunds a charge from stars_charges (link payments and
// subscription periods). handled is false when chargeID is not such a charge,
// so the message-invoice path can try it.
func (r *Router) refundStarsCharge(ctx context.Context, botID, payerID int64, chargeID string) (handled, ok bool, err error) {
	links := r.starsInvoiceLinks()
	if links == nil {
		return false, false, nil
	}
	charge, found, err := links.StarsChargeByChargeID(ctx, chargeID)
	if err != nil {
		return true, false, err
	}
	if !found {
		return false, false, nil
	}
	if charge.Payee.Type != domain.PeerTypeUser || charge.Payee.ID != botID {
		return true, false, errors.New("CHARGE_ID_NOT_FOUND")
	}
	if charge.PayerUserID != payerID {
		return true, false, errors.New("USER_ID_INVALID")
	}
	if charge.Refunded {
		return true, false, errors.New("CHARGE_ALREADY_REFUNDED")
	}
	if err := links.RefundBotStarsCharge(ctx, botID, payerID, chargeID, int(r.clock.Now().Unix())); err != nil {
		if errors.Is(err, domain.ErrStarsInsufficient) {
			return true, false, errors.New("BALANCE_TOO_LOW")
		}
		return true, false, starsErr(err)
	}
	return true, true, nil
}

// onPaymentsGetPaymentReceipt answers payments.getPaymentReceipt for the
// payer's copy of a Stars payment service message (message invoices, invoice
// links and subscription periods).
func (r *Router) onPaymentsGetPaymentReceipt(ctx context.Context, req *tg.PaymentsGetPaymentReceiptRequest) (tg.PaymentsPaymentReceiptClass, error) {
	if req == nil || req.MsgID <= 0 {
		return nil, tgerr.New(400, "MESSAGE_ID_INVALID")
	}
	userID, _, err := r.currentUserID(ctx)
	if err != nil {
		return nil, internalErr()
	}
	peer, err := r.checkedDomainPeerFromInputPeer(ctx, userID, req.Peer)
	if err != nil {
		return nil, err
	}
	if peer.Type != domain.PeerTypeUser || r.deps.Messages == nil {
		return nil, tgerr.New(400, "MESSAGE_ID_INVALID")
	}
	list, err := r.deps.Messages.GetMessages(ctx, userID, []int{req.MsgID})
	if err != nil {
		return nil, internalErr()
	}
	var payment *domain.MessagePaymentAction
	var msgDate int
	for _, m := range list.Messages {
		if m.ID != req.MsgID || m.Peer.Type != domain.PeerTypeUser || m.Peer.ID != peer.ID || m.Media == nil ||
			m.Media.Kind != domain.MessageMediaKindService || m.Media.ServiceAction == nil ||
			m.Media.ServiceAction.Kind != domain.MessageServiceActionPayment {
			continue
		}
		payment = m.Media.ServiceAction.Payment
		msgDate = m.Date
	}
	if payment == nil || payment.ChargeID == "" {
		return nil, tgerr.New(400, "MESSAGE_ID_INVALID")
	}
	botID, title, description, currency, amount, photo := int64(0), payment.Title, payment.Description, payment.Currency, payment.TotalAmount, tg.WebDocumentClass(nil)
	period := 0
	if links := r.starsInvoiceLinks(); links != nil {
		if charge, found, err := links.StarsChargeByChargeID(ctx, payment.ChargeID); err == nil && found {
			if charge.PayerUserID != userID {
				return nil, tgerr.New(400, "MESSAGE_ID_INVALID")
			}
			botID, title, description, amount = charge.Payee.ID, charge.Title, charge.Description, charge.Amount
			if charge.InvoiceSlug != "" {
				if link, ok, err := links.BotInvoiceLinkBySlug(ctx, charge.InvoiceSlug); err == nil && ok {
					photo = tgInvoiceLinkPhoto(link)
					period = link.SubscriptionPeriod
				}
			}
		}
	}
	if botID == 0 && r.deps.Bots != nil {
		invoice, found, err := r.deps.Bots.BotInvoiceByCharge(ctx, payment.ChargeID)
		if err == nil && found {
			if invoice.PayerID != userID {
				return nil, tgerr.New(400, "MESSAGE_ID_INVALID")
			}
			botID, title, description, amount = invoice.BotUserID, invoice.Title, invoice.Description, invoice.Amount
		}
	}
	if botID == 0 {
		botID = peer.ID
	}
	if currency == "" {
		currency = domain.PremiumCurrencyStars
	}
	bot, found, err := r.deps.Users.ByID(ctx, userID, botID)
	if err != nil {
		return nil, internalErr()
	}
	users := []domain.User{}
	if found {
		users = append(users, bot)
	}
	invoice := tg.Invoice{Currency: currency, Prices: []tg.LabeledPrice{{Label: title, Amount: amount}}, TermsURL: r.cfg.StarsTermsURL}
	if period > 0 {
		invoice.SetSubscriptionPeriod(period)
	}
	receipt := &tg.PaymentsPaymentReceiptStars{
		Date: msgDate, BotID: botID, Title: title, Description: description, Invoice: invoice,
		Currency: currency, TotalAmount: amount, TransactionID: payment.ChargeID,
		Users: tgUsersForViewer(userID, users),
	}
	if photo != nil {
		receipt.SetPhoto(photo)
	}
	return receipt, nil
}

// registerStarsMoney wires the wave 3 money MTProto methods.
func (r *Router) registerStarsMoney(d *tlprofile.Dispatcher) {
	registerRPC[*tg.PaymentsGetPaymentReceiptRequest](d, tlprofile.SemanticMethodPaymentsGetPaymentReceipt, func(ctx context.Context, req *tg.PaymentsGetPaymentReceiptRequest) (any, error) {
		return r.onPaymentsGetPaymentReceipt(ctx, req)
	})
	registerRPC[*tg.PaymentsChangeStarsSubscriptionRequest](d, tlprofile.SemanticMethodPaymentsChangeStarsSubscription, func(ctx context.Context, req *tg.PaymentsChangeStarsSubscriptionRequest) (any, error) {
		return r.onPaymentsChangeStarsSubscription(ctx, req)
	})
	registerRPC[*tg.PaymentsFulfillStarsSubscriptionRequest](d, tlprofile.SemanticMethodPaymentsFulfillStarsSubscription, func(ctx context.Context, req *tg.PaymentsFulfillStarsSubscriptionRequest) (any, error) {
		return r.onPaymentsFulfillStarsSubscription(ctx, req)
	})
}
