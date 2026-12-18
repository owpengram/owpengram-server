package bots

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/domain"
	"telesrv/internal/store"
)

// @PremiumBot's username shop: collectible (Fragment-style) usernames sold for
// Stars. Main menu → 🏷 Usernames → Find a username: the user types a name, the
// bot prices it by length and, when it is for sale, posts an XTR invoice. The
// invoice is an ordinary bot invoice (bot_invoices + BotInvoicePayments), so
// the payment, the charge id and the refund are exactly the ones every bot sale
// uses; nothing here touches the Stars ledger directly.
//
//   - Pre-checkout (OnPreCheckoutQuery) re-checks the name before anything is
//     charged and declines the payment when it is gone.
//   - Fulfilment (OnBotInvoicePaid) runs right after the charge commits. It
//     mints the name to the buyer (or moves it out of the vault) under a
//     command key derived from the charge id, so a replayed payment can never
//     mint twice. When the name cannot be delivered any more -- another buyer
//     won the race, the reserved list changed -- the charge is refunded through
//     RefundBotInvoice and the buyer is told.
//
// Availability, the price and the reserved check are always recomputed on the
// server: callback data only ever carries the name, and the amount charged is
// the one the server recorded on the invoice.

const (
	premiumCBUsernames    = premiumCBPrefix + "un"
	premiumCBUsernameFind = premiumCBPrefix + "un:find"
	premiumCBUsernameMine = premiumCBPrefix + "un:my"
	premiumCBUsernameBuy  = premiumCBPrefix + "un:buy:" // + username

	// usernameInvoicePayloadPrefix marks a @PremiumBot username invoice; the
	// name follows. Versioned like the callback data.
	usernameInvoicePayloadPrefix = "un:v1:"

	usernameStateCommand  = "username"
	usernameStateStepFind = "find"
	usernameStateAtKey    = "at"
	// usernameFindTTL bounds how long "send me a name" stays armed: an old
	// prompt must not turn a much later message into a username lookup.
	usernameFindTTL = 30 * time.Minute

	usernameMyListLimit = 50
	usernameSaleActor   = "premiumbot"
	usernameSaleReason  = "bought in @PremiumBot"
	usernameCommandKey  = "premiumbot-username:" // + charge id

	usernameSaleLockStripes = 64

	usernameRulesText     = "Use 4–32 characters: a–z, 0–9 and _. It must start with a letter."
	usernameSalesPaused   = "Username sales are paused right now."
	usernameInvoiceTitle  = "Collectible username"
	usernameInvoiceGone   = "This invoice is no longer valid."
	usernameUnavailableFn = "@%s isn't available."
)

// collectibleUsernameRegistry is the slice of app/usernames.Service the shop
// uses. The registry stays the only owner of collectible usernames.
type collectibleUsernameRegistry interface {
	Collectible(ctx context.Context, username string) (domain.CollectibleUsername, error)
	Mint(ctx context.Context, req domain.MintCollectibleUsernameRequest) (domain.CollectibleUsername, bool, error)
	Transfer(ctx context.Context, req domain.TransferCollectibleUsernameRequest) (domain.CollectibleUsername, bool, error)
	List(ctx context.Context, filter domain.CollectibleUsernameFilter) ([]domain.CollectibleUsername, error)
	Transfers(ctx context.Context, collectibleID int64, limit int) ([]domain.CollectibleUsernameTransfer, error)
	PeerUsernames(ctx context.Context, peer domain.Peer) ([]domain.Username, error)
}

// usernameAvailabilityChecker is the registry-wide occupancy check of the user
// store (postgres.UserStore.CheckUsername): free, or held by userID itself.
type usernameAvailabilityChecker interface {
	CheckUsername(ctx context.Context, userID int64, username string) (bool, error)
}

// WithCollectibleUsernameSales configures the @PremiumBot username shop:
// whether it is open (TELESRV_COLLECTIBLE_USERNAME_SALES_ENABLED) and the
// price list (TELESRV_COLLECTIBLE_USERNAME_PRICES). The registry itself is
// injected later with SetCollectibleUsernames.
func WithCollectibleUsernameSales(enabled bool, prices domain.CollectibleUsernamePrices) Option {
	return func(s *Service) {
		s.usernameSalesEnabled = enabled
		s.usernamePrices = append(domain.CollectibleUsernamePrices(nil), prices...)
	}
}

// SetCollectibleUsernames injects the collectible username registry
// (app/usernames.Service). It is built after the bots service in
// cmd/telesrv/main.go, hence a setter. Without it the shop stays hidden.
func (s *Service) SetCollectibleUsernames(registry collectibleUsernameRegistry) {
	if s != nil && registry != nil {
		s.usernameRegistry = registry
	}
}

func (s *Service) invoicePayments() store.BotInvoicePayments {
	if s == nil {
		return nil
	}
	payments, _ := s.messages.(store.BotInvoicePayments)
	return payments
}

// usernameSalesOpen reports whether the shop can sell right now: switched on,
// priced, with a registry to mint into and a payment store to charge through.
func (s *Service) usernameSalesOpen() bool {
	return s != nil && s.usernameSalesEnabled && s.usernameRegistry != nil &&
		len(s.usernamePrices) > 0 && s.invoicePayments() != nil
}

func (s *Service) usernameSaleLock(name string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(name)))
	return &s.usernameSaleLocks[h.Sum32()%usernameSaleLockStripes]
}

// ---------------------------------------------------------------------------
// Availability
// ---------------------------------------------------------------------------

type usernameVerdict int

const (
	usernameInvalid usernameVerdict = iota
	usernameUnavailable
	usernameTaken
	usernameAlreadyYours
	usernameAvailable
)

type usernameSource int

const (
	usernameSourceFree  usernameSource = iota // nobody holds it: mint
	usernameSourceVault                       // unowned asset in the vault: transfer
	usernameSourceOwn                         // the buyer's own editable username: convert
)

type usernameOffer struct {
	name    string // display form to mint (the vault asset's or the buyer's own casing)
	verdict usernameVerdict
	source  usernameSource
	price   int64
}

// checkCollectibleUsername decides whether buyerID can buy raw right now. A
// name is for sale when it is valid, priced, not on the reserved list
// (domain.ReservedUsernameSet, the same set username/bot/channel registration
// refuse; never sold, not even to its current holder or out of the vault), not
// a bot-only name (ending in "bot"), and
// either free, sitting unowned in the vault, or the buyer's own editable
// username.
func (s *Service) checkCollectibleUsername(ctx context.Context, buyerID int64, raw string) (usernameOffer, error) {
	name := domain.NormalizeUsername(raw)
	offer := usernameOffer{name: name}
	if !domain.ValidCollectibleUsername(name) {
		return offer, nil
	}
	if s.usernameNeverForSale(name) {
		offer.verdict = usernameUnavailable
		return offer, nil
	}
	price, ok := s.usernamePrices.PriceFor(name)
	if !ok {
		offer.verdict = usernameUnavailable
		return offer, nil
	}
	offer.price = price
	if s.usernameRegistry == nil {
		offer.verdict = usernameUnavailable
		return offer, nil
	}
	buyer := domain.Peer{Type: domain.PeerTypeUser, ID: buyerID}
	asset, err := s.usernameRegistry.Collectible(ctx, name)
	switch {
	case err == nil && asset.Status == domain.CollectibleUsernameStatusVault:
		offer.name, offer.verdict, offer.source = asset.Username, usernameAvailable, usernameSourceVault
		return offer, nil
	case err == nil && asset.Status == domain.CollectibleUsernameStatusOwned:
		offer.name = asset.Username
		if asset.Owner == buyer {
			offer.verdict = usernameAlreadyYours
		} else {
			offer.verdict = usernameTaken
		}
		return offer, nil
	case err == nil, errors.Is(err, domain.ErrCollectibleUsernameNotFound):
		// Never minted, or only burned history: the name is back in the pool.
	default:
		return offer, err
	}
	free, err := s.usernameFreeFor(ctx, buyerID, name)
	if err != nil {
		return offer, err
	}
	if !free {
		offer.verdict = usernameTaken
		return offer, nil
	}
	offer.verdict = usernameAvailable
	if s.users != nil {
		if user, found, err := s.users.ByID(ctx, buyerID); err != nil {
			return offer, err
		} else if found && user.Username != "" && strings.EqualFold(user.Username, name) {
			offer.name, offer.source = user.Username, usernameSourceOwn
		}
	}
	return offer, nil
}

// usernameNeverForSale reports a name the shop must never sell, to anybody:
// the registration blocklist (config.ReservedUsernames, the same set every
// self-service username path refuses) and names ending in "bot", which belong
// to bots only while the shop sells to accounts. Both read as "isn't
// available" without saying why.
func (s *Service) usernameNeverForSale(name string) bool {
	return s.reserved.Contains(name) || domain.BotOnlyUsername(name)
}

// usernameFreeFor reports whether nobody but buyerID holds name as a username
// of a user, bot or channel.
func (s *Service) usernameFreeFor(ctx context.Context, buyerID int64, name string) (bool, error) {
	if s.users == nil {
		return false, nil
	}
	if checker, ok := s.users.(usernameAvailabilityChecker); ok {
		free, err := checker.CheckUsername(ctx, buyerID, name)
		if err != nil || !free {
			return false, err
		}
	} else if u, found, err := s.users.ByUsername(ctx, name); err != nil {
		return false, err
	} else if found && u.ID != buyerID {
		return false, nil
	}
	if s.channels != nil {
		if _, found, err := s.channels.ResolvePublicChannelUsername(ctx, buyerID, name); err != nil {
			return false, err
		} else if found {
			return false, nil
		}
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// "Send me a name" state
// ---------------------------------------------------------------------------

func (s *Service) armUsernameFind(ctx context.Context, userID int64) {
	if s.bots == nil {
		return
	}
	if err := s.bots.UpsertBotChatState(ctx, domain.BotChatState{
		BotUserID: domain.PremiumBotUserID, UserID: userID,
		Command: usernameStateCommand, Step: usernameStateStepFind,
		Draft: map[string]string{usernameStateAtKey: strconv.FormatInt(s.now().Unix(), 10)},
	}); err != nil {
		s.log.Warn("premiumbot: save username find state", zap.Int64("user_id", userID), zap.Error(err))
	}
}

// usernameFindArmed reports whether the user's next message is a username
// query. An expired prompt is cleared and reported as not armed.
func (s *Service) usernameFindArmed(ctx context.Context, userID int64) bool {
	if s.bots == nil {
		return false
	}
	state, found, err := s.bots.GetBotChatState(ctx, domain.PremiumBotUserID, userID)
	if err != nil || !found {
		return false
	}
	if state.Command != usernameStateCommand || state.Step != usernameStateStepFind {
		return false
	}
	at, err := strconv.ParseInt(state.Draft[usernameStateAtKey], 10, 64)
	if err != nil || s.now().Sub(time.Unix(at, 0)) > usernameFindTTL {
		s.clearPremiumState(ctx, userID)
		return false
	}
	return true
}

// clearPremiumState drops any @PremiumBot dialog state; reports whether there
// was one.
func (s *Service) clearPremiumState(ctx context.Context, userID int64) bool {
	if s.bots == nil {
		return false
	}
	if _, found, err := s.bots.GetBotChatState(ctx, domain.PremiumBotUserID, userID); err != nil || !found {
		return false
	}
	if err := s.bots.DeleteBotChatState(ctx, domain.PremiumBotUserID, userID); err != nil {
		s.log.Warn("premiumbot: clear state", zap.Int64("user_id", userID), zap.Error(err))
	}
	return true
}

// ---------------------------------------------------------------------------
// Pages
// ---------------------------------------------------------------------------

func premiumStars(n int64) string { return strconv.FormatInt(n, 10) + " ⭐" }

func (s *Service) premiumUsernamesPage() botReply {
	var t premiumText
	t.bold("🏷 Usernames")
	t.plain("\n\nBuy a collectible username for " + premiumStarsShort() +
		". It's yours, shows with a badge, and you can turn it on in your profile.")
	return t.reply(premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton("🔎 Find a username", premiumCBUsernameFind)},
		[]domain.MarkupButton{premiumCallbackButton("📋 My usernames", premiumCBUsernameMine)},
		premiumBackRow(premiumCBMain),
	))
}

func (s *Service) premiumUsernameFindPage() botReply {
	var t premiumText
	t.bold("🔎 Find a username")
	t.plain("\n\nSend me the name you want, with or without @.\n" + usernameRulesText + "\n\n/cancel to stop.")
	return t.reply(premiumKeyboard(premiumBackRow(premiumCBUsernames)))
}

func usernameRetryKeyboard() *domain.MessageReplyMarkup {
	return premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton("🔎 Try another", premiumCBUsernameFind)},
		premiumBackRow(premiumCBUsernames),
	)
}

// premiumUsernameOfferPage renders the outcome of a lookup.
func (s *Service) premiumUsernameOfferPage(ctx context.Context, userID int64, offer usernameOffer) botReply {
	var t premiumText
	switch offer.verdict {
	case usernameInvalid:
		t.plain("That isn't a valid username.\n" + usernameRulesText + "\n\nSend another name or /cancel.")
		return t.reply(premiumKeyboard(premiumBackRow(premiumCBUsernames)))
	case usernameUnavailable:
		t.bold("@" + offer.name)
		t.plain(" isn't available.")
		return t.reply(usernameRetryKeyboard())
	case usernameTaken:
		t.bold("@" + offer.name)
		t.plain(" is taken.")
		return t.reply(usernameRetryKeyboard())
	case usernameAlreadyYours:
		t.bold("@" + offer.name)
		t.plain(" is already yours.")
		return t.reply(premiumKeyboard(
			[]domain.MarkupButton{premiumCallbackButton("📋 My usernames", premiumCBUsernameMine)},
			[]domain.MarkupButton{premiumCallbackButton("🔎 Try another", premiumCBUsernameFind)},
			premiumBackRow(premiumCBUsernames),
		))
	}
	acc := s.premiumAccount(ctx, userID)
	t.plain("🏷 ")
	t.bold("@" + offer.name)
	t.plain(" is available\n\nPrice: ")
	t.bold(premiumStars(offer.price))
	if acc.hasBalance {
		t.plain("\nYour balance: " + premiumStars(acc.balance))
	}
	if acc.hasPaid {
		t.plain("\nBought Stars available: " + premiumStars(acc.paid))
		if acc.paid < offer.price {
			t.plain("\n\n" + paidOnlyNote + " Top up to buy this name.")
		}
	}
	if offer.source == usernameSourceOwn {
		t.plain("\n\nThis is your current username. Buying it makes it a collectible; it stays yours.")
	}
	return t.reply(premiumKeyboard(
		[]domain.MarkupButton{{
			Type:  domain.MarkupButtonCallback,
			Text:  "Buy for " + premiumStars(offer.price),
			Data:  []byte(premiumCBUsernameBuy + offer.name),
			Style: domain.MarkupButtonStyleSuccess,
		}},
		premiumBackRow(premiumCBUsernames),
	))
}

// premiumMyUsernamesPage lists the caller's collectible usernames, read-only:
// turning them on and off is account.toggleUsername in the client.
func (s *Service) premiumMyUsernamesPage(ctx context.Context, userID int64) botReply {
	var t premiumText
	t.bold("📋 My usernames")
	t.plain("\n\n")
	keyboard := premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton("🔎 Find a username", premiumCBUsernameFind)},
		premiumBackRow(premiumCBUsernames),
	)
	if s.usernameRegistry == nil {
		t.plain("Usernames are not available right now.")
		return t.reply(keyboard)
	}
	peer := domain.Peer{Type: domain.PeerTypeUser, ID: userID}
	assets, err := s.usernameRegistry.List(ctx, domain.CollectibleUsernameFilter{
		Status: domain.CollectibleUsernameStatusOwned, Owner: peer, Limit: usernameMyListLimit,
	})
	if err != nil {
		s.log.Warn("premiumbot: list collectible usernames", zap.Int64("user_id", userID), zap.Error(err))
		t.plain("Could not load your usernames right now. Please try again later.")
		return t.reply(keyboard)
	}
	if len(assets) == 0 {
		t.plain("You don't have collectible usernames yet.")
		return t.reply(keyboard)
	}
	active := map[string]bool{}
	if rows, err := s.usernameRegistry.PeerUsernames(ctx, peer); err == nil {
		for _, row := range rows {
			if row.Collectible() {
				active[strings.ToLower(row.Username)] = row.Active
			}
		}
	}
	for i, asset := range assets {
		if i > 0 {
			t.plain("\n")
		}
		t.plain("• ")
		t.bold("@" + asset.Username)
		state := "off"
		if active[strings.ToLower(asset.Username)] {
			state = "on"
		}
		t.plain(" — " + state)
		if !asset.PurchaseDate.IsZero() {
			t.plain(" · bought " + asset.PurchaseDate.UTC().Format("2006-01-02"))
		}
	}
	t.plain("\n\nTurn them on or off in Settings → Username.")
	return t.reply(keyboard)
}

// premiumUsernameQuery answers the message typed after "Find a username". An
// invalid name keeps the prompt armed so the user can just type again; any
// real lookup ends it.
func (s *Service) premiumUsernameQuery(ctx context.Context, userID int64, text string) botReply {
	offer, err := s.checkCollectibleUsername(ctx, userID, text)
	if err != nil {
		s.log.Warn("premiumbot: check username", zap.Int64("user_id", userID), zap.Error(err))
		s.clearPremiumState(ctx, userID)
		var t premiumText
		t.plain("Could not check this name right now. Please try again later.")
		return t.reply(usernameRetryKeyboard())
	}
	if offer.verdict != usernameInvalid {
		s.clearPremiumState(ctx, userID)
	}
	return s.premiumUsernameOfferPage(ctx, userID, offer)
}

// ---------------------------------------------------------------------------
// Callbacks
// ---------------------------------------------------------------------------

// onPremiumUsernameCallback serves the pm:v1:un* buttons. It returns the page
// to show and an optional toast.
func (s *Service) onPremiumUsernameCallback(ctx context.Context, query domain.BotCallbackQuery, data string) (domain.BotCallbackAnswer, botReply) {
	userID := query.UserID
	if !s.usernameSalesOpen() {
		return domain.BotCallbackAnswer{Message: usernameSalesPaused}, s.premiumMainMenu(ctx, userID)
	}
	switch {
	case data == premiumCBUsernames:
		return domain.BotCallbackAnswer{}, s.premiumUsernamesPage()
	case data == premiumCBUsernameFind:
		s.armUsernameFind(ctx, userID)
		return domain.BotCallbackAnswer{}, s.premiumUsernameFindPage()
	case data == premiumCBUsernameMine:
		return domain.BotCallbackAnswer{}, s.premiumMyUsernamesPage(ctx, userID)
	case strings.HasPrefix(data, premiumCBUsernameBuy):
		return s.onPremiumUsernameBuyTap(ctx, userID, strings.TrimPrefix(data, premiumCBUsernameBuy))
	}
	return domain.BotCallbackAnswer{Message: premiumStaleButtonText}, s.premiumMainMenu(ctx, userID)
}

// onPremiumUsernameBuyTap re-checks the tapped name from scratch and posts its
// invoice. The callback data only names the name; the price is recomputed here
// and recorded on the invoice by the server.
func (s *Service) onPremiumUsernameBuyTap(ctx context.Context, userID int64, raw string) (domain.BotCallbackAnswer, botReply) {
	offer, err := s.checkCollectibleUsername(ctx, userID, raw)
	if err != nil {
		s.log.Warn("premiumbot: check username before invoice", zap.Int64("user_id", userID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: "Could not check this name right now. Please try again later."}, s.premiumUsernamesPage()
	}
	if offer.verdict == usernameInvalid {
		return domain.BotCallbackAnswer{Message: premiumStaleButtonText}, s.premiumUsernamesPage()
	}
	page := s.premiumUsernameOfferPage(ctx, userID, offer)
	if offer.verdict != usernameAvailable {
		return domain.BotCallbackAnswer{Message: "@" + offer.name + " is no longer available."}, page
	}
	if err := s.sendUsernameInvoice(ctx, userID, offer); err != nil {
		s.log.Warn("premiumbot: send username invoice", zap.Int64("user_id", userID), zap.Error(err))
		return domain.BotCallbackAnswer{Message: "Could not send the invoice right now. Please try again later."}, page
	}
	return domain.BotCallbackAnswer{Message: premiumInvoiceSentText}, page
}

func usernameInvoicePayload(name string) string { return usernameInvoicePayloadPrefix + name }

func parseUsernameInvoicePayload(payload string) (string, bool) {
	name, ok := strings.CutPrefix(payload, usernameInvoicePayloadPrefix)
	if !ok || !domain.ValidCollectibleUsername(name) {
		return "", false
	}
	return name, true
}

// sendUsernameInvoice posts the XTR invoice for offer and records the price
// in bot_invoices in the same transaction (CreateBotInvoiceMessage).
func (s *Service) sendUsernameInvoice(ctx context.Context, userID int64, offer usernameOffer) error {
	payments := s.invoicePayments()
	if payments == nil {
		return domain.ErrBotInvoiceInvalid
	}
	if s.serviceBotRecipientBlocked(ctx, domain.PremiumBotUserID, userID) {
		return domain.ErrBotInvoiceInvalid
	}
	now := int(s.now().Unix())
	title := usernameInvoiceTitle
	description := "@" + offer.name + " as a collectible username on your profile. It's yours to keep."
	if offer.source == usernameSourceOwn {
		description = "Turn your username @" + offer.name + " into a collectible. It stays yours."
	}
	invoice := domain.BotInvoice{
		BotUserID: domain.PremiumBotUserID, ChatID: userID, Title: title, Description: description,
		Amount: offer.price, Currency: domain.PremiumCurrencyStars, Payload: usernameInvoicePayload(offer.name), Date: now,
	}
	media := &domain.MessageMedia{Kind: domain.MessageMediaKindInvoice, ProductInvoice: &domain.Invoice{
		Title: title, Description: description, AmountStars: offer.price, StartParam: invoice.Payload,
	}}
	if !media.ProductInvoice.Valid() {
		return domain.ErrBotInvoiceInvalid
	}
	markup := premiumKeyboard([]domain.MarkupButton{{
		Type:  domain.MarkupButtonBuy,
		Text:  fmt.Sprintf("Pay %d %s", offer.price, premiumStarsShort()),
		Style: domain.MarkupButtonStyleSuccess,
	}})
	_, err := payments.CreateBotInvoiceMessage(ctx, invoice, domain.SendPrivateTextRequest{
		SenderUserID: domain.PremiumBotUserID, RecipientUserID: userID, RandomID: s.botReplyRandomID(),
		Media: media, ReplyMarkup: markup, Date: now,
	})
	return err
}

// ---------------------------------------------------------------------------
// Payment
// ---------------------------------------------------------------------------

// OnPreCheckoutQuery answers pre-checkout for the built-in bots that sell
// something (rpc.serviceBotPreCheckout). Only @PremiumBot's username invoices
// qualify; anything else is not handled here.
func (s *Service) OnPreCheckoutQuery(ctx context.Context, query domain.BotPreCheckoutQuery) (domain.BotPreCheckoutAnswer, bool, error) {
	if s == nil || query.BotUserID != domain.PremiumBotUserID {
		return domain.BotPreCheckoutAnswer{}, false, nil
	}
	name, ok := parseUsernameInvoicePayload(query.Payload)
	if !ok || query.Currency != domain.PremiumCurrencyStars || query.TotalAmount <= 0 {
		return domain.BotPreCheckoutAnswer{Error: usernameInvoiceGone}, true, nil
	}
	if !s.usernameSalesOpen() {
		return domain.BotPreCheckoutAnswer{Error: usernameSalesPaused}, true, nil
	}
	offer, err := s.checkCollectibleUsername(ctx, query.UserID, name)
	if err != nil {
		return domain.BotPreCheckoutAnswer{}, true, err
	}
	switch offer.verdict {
	case usernameAvailable:
		if paid, ok := s.paidStarsAvailable(ctx, query.UserID); ok && paid < query.TotalAmount {
			return domain.BotPreCheckoutAnswer{Error: fmt.Sprintf(
				"Usernames are paid only with Stars you bought. You have %d bought Stars; top up in @PremiumBot.", paid)}, true, nil
		}
		return domain.BotPreCheckoutAnswer{OK: true}, true, nil
	case usernameAlreadyYours:
		return domain.BotPreCheckoutAnswer{Error: "@" + offer.name + " is already yours."}, true, nil
	default:
		return domain.BotPreCheckoutAnswer{Error: "@" + offer.name + " is no longer available."}, true, nil
	}
}

// OnBotInvoicePaid fulfils a paid invoice of a built-in bot right after the
// charge committed (rpc.serviceBotInvoiceFulfiller). invoice carries the
// payer and the charge id. Reports whether the invoice was this service's.
func (s *Service) OnBotInvoicePaid(ctx context.Context, invoice domain.BotInvoice) bool {
	if s == nil || invoice.BotUserID != domain.PremiumBotUserID {
		return false
	}
	if invoice.PayerID <= 0 || invoice.ChargeID == "" || invoice.Refunded {
		return true
	}
	name, ok := parseUsernameInvoicePayload(invoice.Payload)
	if !ok {
		s.log.Error("premiumbot: paid invoice with an unknown payload", zap.Int64("invoice_id", invoice.ID))
		s.refundUsernamePurchase(ctx, invoice, invoice.Payload, usernameUnavailableFn)
		return true
	}
	s.fulfilUsernamePurchase(ctx, invoice, name)
	return true
}

// fulfilUsernamePurchase delivers name to the payer or refunds the charge.
// The name lock serialises fulfilments of one name in this process; across
// processes the registry's own row locks and unique keys decide, and the
// loser's store call fails with ErrUsernameOccupied, which is refunded.
func (s *Service) fulfilUsernamePurchase(ctx context.Context, invoice domain.BotInvoice, name string) {
	mu := s.usernameSaleLock(name)
	mu.Lock()
	defer mu.Unlock()

	buyer := domain.Peer{Type: domain.PeerTypeUser, ID: invoice.PayerID}
	key := usernameCommandKey + invoice.ChargeID
	if s.usernameRegistry == nil {
		s.refundUsernamePurchase(ctx, invoice, name, usernameUnavailableFn)
		return
	}
	// The reserved list and the bot-only rule are re-checked after payment as
	// well: such a name is never sold, even if the list changed between the
	// invoice and the payment. A name this very charge already delivered (a
	// replayed payment) is left alone.
	if s.usernameNeverForSale(name) {
		if !s.usernameDeliveredBy(ctx, name, buyer, key) {
			s.refundUsernamePurchase(ctx, invoice, name, usernameUnavailableFn)
		}
		return
	}
	var (
		asset   domain.CollectibleUsername
		changed bool
		err     error
	)
	current, lookupErr := s.usernameRegistry.Collectible(ctx, name)
	if lookupErr == nil && current.Status == domain.CollectibleUsernameStatusVault {
		asset, changed, err = s.usernameRegistry.Transfer(ctx, domain.TransferCollectibleUsernameRequest{
			Username: current.Username, To: buyer, Actor: usernameSaleActor, Reason: usernameSaleReason,
			CommandKey: key, RequireVault: true,
		})
	} else {
		// Free names, the buyer's own editable username (converted in the same
		// store transaction) and replays all go through Mint: a recorded
		// command key returns the asset it minted before any occupancy check.
		asset, changed, err = s.usernameRegistry.Mint(ctx, domain.MintCollectibleUsernameRequest{
			Username: name, Owner: buyer, PurchaseDate: s.now().UTC(),
			Currency: domain.CollectibleCurrencyStars, Amount: invoice.Amount,
			Actor: usernameSaleActor, Reason: usernameSaleReason, CommandKey: key,
			ConvertOwnerUsername: true,
		})
	}
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrCollectibleUsernameLimit):
			s.refundUsernamePurchase(ctx, invoice, name, fmt.Sprintf(
				"You already have the maximum of %d collectible usernames.", domain.MaxPeerCollectibleUsernames))
		case errors.Is(err, domain.ErrUsernameOccupied) && lookupErr == nil && current.Owned() && current.Owner == buyer:
			// Paid a second invoice for a name this buyer already owns.
			s.refundUsernamePurchase(ctx, invoice, current.Username, "@%s is already yours.")
		case errors.Is(err, domain.ErrUsernameOccupied), errors.Is(err, domain.ErrCollectibleUsernameBurned),
			errors.Is(err, domain.ErrCollectibleUsernameNotFound):
			s.refundUsernamePurchase(ctx, invoice, name, "@%s was taken before your payment went through.")
		default:
			s.log.Error("premiumbot: deliver collectible username", zap.String("username", name),
				zap.Int64("user_id", buyer.ID), zap.Error(err))
			s.refundUsernamePurchase(ctx, invoice, name, "Could not deliver @%s.")
		}
		return
	}
	if asset.Owner != buyer {
		// A replayed key whose asset has since moved on: it was delivered.
		return
	}
	// A conversion cleared users.username; drop the cached base user.
	s.invalidateUserCache(ctx, buyer.ID)
	if !changed {
		return // replayed payment: delivered before, nothing new to say
	}
	mu2 := s.serviceBotReplyLock(domain.PremiumBotUserID, buyer.ID)
	mu2.Lock()
	defer mu2.Unlock()
	var t premiumText
	t.plain("🎉 ")
	t.bold("@" + asset.Username)
	t.plain(" is yours.\n\nIt's on your profile now. Manage it in Settings → Username, where collectible usernames can be turned on and off.")
	s.sendServiceBotReply(ctx, domain.PremiumBotUserID, buyer.ID, t.reply(premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton("📋 My usernames", premiumCBUsernameMine)},
		[]domain.MarkupButton{premiumCallbackButton("‹ Back to menu", premiumCBMain)},
	)))
}

// usernameDeliveredBy reports whether name is owned by buyer through the
// command key of this charge.
func (s *Service) usernameDeliveredBy(ctx context.Context, name string, buyer domain.Peer, key string) bool {
	asset, err := s.usernameRegistry.Collectible(ctx, name)
	if err != nil || !asset.Owned() || asset.Owner != buyer {
		return false
	}
	transfers, err := s.usernameRegistry.Transfers(ctx, asset.ID, 200)
	if err != nil {
		return false
	}
	for _, tr := range transfers {
		if tr.CommandKey == key {
			return true
		}
	}
	return false
}

// refundUsernamePurchase refunds the charge through the bot invoice refund
// path and tells the buyer. reasonFormat may carry one %s for the name.
func (s *Service) refundUsernamePurchase(ctx context.Context, invoice domain.BotInvoice, name, reasonFormat string) {
	reason := reasonFormat
	if strings.Contains(reasonFormat, "%s") {
		reason = fmt.Sprintf(reasonFormat, name)
	}
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if err = s.RefundBotInvoice(ctx, domain.PremiumBotUserID, invoice.PayerID, invoice.ChargeID, int(s.now().Unix())); err == nil {
			break
		}
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, invoice.PayerID)
	mu.Lock()
	defer mu.Unlock()
	var t premiumText
	if err != nil {
		s.log.Error("premiumbot: refund username purchase", zap.Int64("invoice_id", invoice.ID),
			zap.Int64("user_id", invoice.PayerID), zap.String("charge_id", invoice.ChargeID), zap.Error(err))
		t.plain(reason + " The refund didn't go through yet. Please contact support.")
	} else {
		t.plain(reason + " " + premiumStars(invoice.Amount) + " were refunded.")
	}
	s.sendServiceBotReply(ctx, domain.PremiumBotUserID, invoice.PayerID, t.reply(premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton("🔎 Try another", premiumCBUsernameFind)},
		[]domain.MarkupButton{premiumCallbackButton("‹ Back to menu", premiumCBMain)},
	)))
}
