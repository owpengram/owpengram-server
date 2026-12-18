package bots

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/links"
)

// @premiumbot's inline menu (xRocket style): one message whose text and inline
// keyboard are edited in place on every button tap, with "‹ Back" on every
// page. Taps are answered by OnCallbackQuery synchronously (the RPC edge never
// pushes them to a Bot API queue, see rpc.ServiceBotCallbacks).
//
// Callback data is "pm:v1:<page>[:arg]". The version segment lets a future
// layout change recognise buttons from an older message and answer them with
// a "this menu is out of date" toast plus a fresh menu instead of guessing.
const (
	premiumCBPrefix  = "pm:v1:"
	premiumCBMain    = premiumCBPrefix + "m"
	premiumCBStatus  = premiumCBPrefix + "st"
	premiumCBBuy     = premiumCBPrefix + "buy"
	premiumCBInvoice = premiumCBPrefix + "inv:" // + plan months
	premiumCBGift    = premiumCBPrefix + "gift"
	premiumCBStars   = premiumCBPrefix + "stars"
	premiumCBClaim   = premiumCBPrefix + "claim"
	premiumCBHistory = premiumCBPrefix + "hist"
	premiumCBAbout   = premiumCBPrefix + "about"
	premiumCBNoop    = premiumCBPrefix + "nop"

	// premiumMenuEditMaxAge: a menu message older than this is not edited in
	// place (it has long scrolled out of view); the tap posts a new menu.
	premiumMenuEditMaxAge = serviceBotMenuEditMaxAge

	premiumMiniAppPath = "/miniapps/premium/"

	premiumStaleButtonText = serviceBotMenuStaleText
	premiumInvoiceSentText = "Invoice sent below 👇"
)

// WithPremiumMiniAppURL sets the @premiumbot mini app URL shown as the
// full-width "Open app" web_app button at the bottom of the main menu. Empty
// (or anything that is not an absolute https URL) hides the button.
func WithPremiumMiniAppURL(rawURL string) Option {
	return func(s *Service) {
		rawURL = strings.TrimSpace(rawURL)
		if u, err := url.Parse(rawURL); err != nil || u.Scheme != "https" || u.Host == "" {
			rawURL = ""
		}
		s.premiumMiniAppURL = rawURL
	}
}

// WithTermsURLs sets the Stars and Premium terms pages @premiumbot links
// (internal/terms). Anything that is not an absolute http(s) URL links none.
func WithTermsURLs(starsURL, premiumURL string) Option {
	return func(s *Service) {
		s.starsTermsURL = absoluteHTTPURL(starsURL)
		s.premiumTermsURL = absoluteHTTPURL(premiumURL)
	}
}

func absoluteHTTPURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if u, err := url.Parse(rawURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return rawURL
}

// premiumTermsNote ends a page with "By paying you accept the <terms>."
// when the server publishes those terms.
func premiumTermsNote(t *premiumText, label, termsURL string) {
	if termsURL == "" {
		return
	}
	t.plain("\n\nBy paying you accept the ")
	t.link(label, termsURL)
	t.plain(".")
}

// PremiumMiniAppURL derives <publicBaseURL>/miniapps/premium/ under the same
// rule maptiles.PublicURLTemplate uses for the server's own public address:
// the base must be set, actually served by this installation (the public link
// Web listener is on) and not the project-website default. A web_app button
// also needs https. enabled is TELESRV_BUILTIN_MINIAPPS_ENABLED.
func PremiumMiniAppURL(publicBaseURL string, publicWebServed, enabled bool) string {
	if !enabled || !publicWebServed {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	if base == "" || strings.EqualFold(base, strings.TrimRight(links.DefaultPublicBaseURL, "/")) {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return base + premiumMiniAppPath
}

// starsBalanceSource is the optional balance read of the Stars service
// (app/stars.Service.GetBalance); the menu shows the balance when the wired
// starsClaimSource also offers it.
type starsBalanceSource interface {
	GetBalance(ctx context.Context, userID int64) (domain.StarsBalance, error)
}

// ---------------------------------------------------------------------------
// Rendering helpers
// ---------------------------------------------------------------------------

// premiumText builds message text together with its entities (the shared
// menuText of servicebot_menu.go).
type premiumText = menuText

func premiumCallbackButton(text, data string) domain.MarkupButton {
	return menuCallbackButton(text, data)
}

func premiumBackRow(data string) []domain.MarkupButton {
	return []domain.MarkupButton{premiumCallbackButton("‹ Back", data)}
}

func premiumKeyboard(rows ...[]domain.MarkupButton) *domain.MessageReplyMarkup {
	return menuKeyboard(rows...)
}

// premiumStarsShort is the currency's short name for buttons: the last word
// of the branded Stars name ("OwpenGram Stars" -> "Stars").
func premiumStarsShort() string {
	name := strings.TrimSpace(branding.StarsName())
	if i := strings.LastIndexByte(name, ' '); i >= 0 && i+1 < len(name) {
		return name[i+1:]
	}
	if name == "" {
		return "Stars"
	}
	return name
}

func premiumPlanLabel(plan domain.PremiumPlan) string {
	if label := strings.TrimSpace(plan.Label); label != "" {
		return label
	}
	return fmt.Sprintf("%d months", plan.Months)
}

// premiumAccount is what the main menu and the status page show about the
// tapping account.
type premiumAccount struct {
	activeUntil time.Time // zero when Premium is not active
	known       bool      // false when the user row could not be read
	balance     int64
	hasBalance  bool
	paid        int64 // purchased Stars left for Premium and usernames
	hasPaid     bool  // paid-only mode is on and paid could be read
}

// starsPaidSource reads the purchased Stars budget (stars.Service).
type starsPaidSource interface {
	PaidStarsAvailable(ctx context.Context, userID int64) (int64, bool, error)
}

// paidStarsAvailable is the purchased Stars budget; ok=false when paid-only
// mode is off or the budget cannot be read (the payment store still decides).
func (s *Service) paidStarsAvailable(ctx context.Context, userID int64) (int64, bool) {
	if !s.starsPaidOnly {
		return 0, false
	}
	src, ok := s.stars.(starsPaidSource)
	if !ok {
		return 0, false
	}
	paid, ok, err := src.PaidStarsAvailable(ctx, userID)
	if err != nil || !ok {
		return 0, false
	}
	return paid, true
}

// PaidStarsForPremium is the buyer's purchased Stars budget for the Premium
// checkout form; ok=false when paid-only mode is off or unknown.
func (s *Service) PaidStarsForPremium(ctx context.Context, userID int64) (int64, bool) {
	if s == nil {
		return 0, false
	}
	return s.paidStarsAvailable(ctx, userID)
}

// NotifyPaidStarsRequired explains in the @PremiumBot chat why a Premium
// payment was refused and offers the Top Up page.
func (s *Service) NotifyPaidStarsRequired(ctx context.Context, userID, price int64) {
	if s == nil || userID <= 0 {
		return
	}
	paid, _ := s.paidStarsAvailable(ctx, userID)
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
	mu.Lock()
	defer mu.Unlock()
	stars := branding.StarsName()
	var t premiumText
	t.bold("⚠️ Premium wasn't bought")
	t.plain(fmt.Sprintf("\n\nPremium costs %d %s and is paid only with %s you bought. You have ", price, premiumStarsShort(), stars))
	t.bold(strconv.FormatInt(paid, 10))
	t.plain(" bought " + stars + ".\n\nFree " + stars + " (the sign-up bonus and /claim) and " + stars +
		" received from other people still pay for gifts and everything else. Top up to buy Premium.")
	s.sendServiceBotReply(ctx, domain.PremiumBotUserID, userID, t.reply(premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton("⭐ Top Up "+stars, premiumCBStars)},
	)))
}

// paidOnlyNote explains the rule in one line.
const paidOnlyNote = "Premium and usernames are paid only with Stars you bought. Free and received Stars still pay for gifts and everything else."

func (s *Service) premiumAccount(ctx context.Context, userID int64) premiumAccount {
	var acc premiumAccount
	if s.users != nil {
		if user, found, err := s.users.ByID(ctx, userID); err == nil && found {
			acc.known = true
			if user.PremiumUntil > 0 && int64(user.PremiumUntil) > s.now().Unix() {
				acc.activeUntil = time.Unix(int64(user.PremiumUntil), 0).UTC()
			}
		}
	}
	if src, ok := s.stars.(starsBalanceSource); ok {
		if bal, err := src.GetBalance(ctx, userID); err == nil {
			acc.balance, acc.hasBalance = bal.Balance, true
		}
	}
	acc.paid, acc.hasPaid = s.paidStarsAvailable(ctx, userID)
	return acc
}

func (s *Service) premiumPlans(ctx context.Context) []domain.PremiumPlan {
	if s.premium == nil {
		return nil
	}
	plans, err := s.premium.Plans(ctx)
	if err != nil {
		return nil
	}
	out := make([]domain.PremiumPlan, 0, len(plans))
	for _, plan := range plans {
		if plan.Enabled && plan.Valid() {
			out = append(out, plan)
		}
	}
	return out
}

func (s *Service) premiumClaimEnabled() bool {
	return s.stars != nil && s.starsMonthlyClaim > 0
}

// ---------------------------------------------------------------------------
// Pages
// ---------------------------------------------------------------------------

// premiumMainMenu is the menu /start, /menu and any unrecognised text open.
func (s *Service) premiumMainMenu(ctx context.Context, userID int64) botReply {
	acc := s.premiumAccount(ctx, userID)
	stars := branding.StarsName()

	// Kept deliberately short: the menu must fit a phone screen without
	// scrolling, and button labels must not get truncated.
	var t premiumText
	switch {
	case !acc.activeUntil.IsZero():
		t.plain("⭐ Premium until ")
		t.bold(acc.activeUntil.Format("2006-01-02"))
	case acc.known:
		t.plain("⭐ Premium: not active")
	default:
		t.plain("⭐ ")
		t.bold(branding.PremiumName())
	}
	if acc.hasBalance {
		t.plain("\n💰 ")
		t.bold(strconv.FormatInt(acc.balance, 10))
		t.plain(" " + stars)
		if acc.hasPaid {
			t.plain(" (bought: " + strconv.FormatInt(acc.paid, 10) + ")")
		}
	}

	status := "⭐ Get Premium"
	if !acc.activeUntil.IsZero() {
		status = "⭐ Premium until " + acc.activeUntil.Format("2006-01-02")
	}
	starsButton := "⭐ " + premiumStarsShort()
	switch {
	case s.cryptoPayOpen():
		starsButton = "⭐ Buy " + premiumStarsShort()
	case s.premiumClaimEnabled():
		starsButton = "⭐ Free " + premiumStarsShort()
	}
	rows := [][]domain.MarkupButton{
		{premiumCallbackButton(status, premiumCBStatus)},
		{premiumCallbackButton("💎 Buy Premium", premiumCBBuy), premiumCallbackButton("🎁 Gift Premium", premiumCBGift)},
		{premiumCallbackButton(starsButton, premiumCBStars), premiumCallbackButton("📜 History", premiumCBHistory)},
		{premiumCallbackButton("ℹ️ About", premiumCBAbout)},
	}
	if s.usernameSalesOpen() {
		// Paired with About so the menu does not grow a row.
		rows[3] = append(rows[3], premiumCallbackButton("🏷 Usernames", premiumCBUsernames))
	}
	if s.premiumMiniAppURL != "" {
		rows = append(rows, []domain.MarkupButton{{Type: domain.MarkupButtonWebView, Text: "📱 Open app", URL: s.premiumMiniAppURL}})
	}
	return t.reply(premiumKeyboard(rows...))
}

func (s *Service) premiumStatusPage(ctx context.Context, userID int64) botReply {
	acc := s.premiumAccount(ctx, userID)
	var t premiumText
	t.bold("⭐ Premium status")
	t.plain("\n\n")
	buy := "💎 Buy Premium"
	switch {
	case !acc.known:
		t.plain("Could not check your Premium status right now. Please try again later.")
	case !acc.activeUntil.IsZero():
		t.plain("You have " + branding.PremiumName() + " until ")
		t.bold(acc.activeUntil.Format("2006-01-02"))
		t.plain(" (UTC).\n\nBuying another plan extends it.")
		buy = "💎 Extend Premium"
	default:
		t.plain("You do not have an active Premium subscription.\n\nTap ")
		t.bold("Buy Premium")
		t.plain(" to see the plans.")
	}
	return t.reply(premiumKeyboard(
		[]domain.MarkupButton{premiumCallbackButton(buy, premiumCBBuy)},
		premiumBackRow(premiumCBMain),
	))
}

// premiumBuyPage lists the plans as buttons; a tap posts that plan's invoice.
func (s *Service) premiumBuyPage(ctx context.Context) botReply {
	plans := s.premiumPlans(ctx)
	var t premiumText
	t.bold("💎 Buy Premium")
	if len(plans) == 0 {
		t.plain("\n\nPremium plans are not available right now. Please try again later.")
		return t.reply(premiumKeyboard(premiumBackRow(premiumCBMain)))
	}
	t.plain("\n\nChoose a plan. I'll send an invoice you can pay with " + branding.StarsName() + ".\n")
	rows := make([][]domain.MarkupButton, 0, len(plans)+1)
	for _, plan := range plans {
		label := premiumPlanLabel(plan)
		t.plain(fmt.Sprintf("\n• %s — %d days for %d %s", label, plan.DurationDays, plan.AmountStars, premiumStarsShort()))
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton(
			fmt.Sprintf("💎 %s · %d %s", label, plan.AmountStars, premiumStarsShort()),
			fmt.Sprintf("%s%d", premiumCBInvoice, plan.Months),
		)})
	}
	if s.starsPaidOnly {
		t.plain("\n\n⚠️ Premium is paid only with " + branding.StarsName() + " you bought (")
		t.bold("⭐ " + branding.StarsName() + " → Top Up")
		t.plain("). Free and received " + branding.StarsName() + " don't count.")
	}
	t.plain("\n\nTo gift Premium to someone else, use ")
	t.bold("Gift Premium")
	t.plain(" in the menu.")
	premiumTermsNote(&t, branding.PremiumName()+" terms", s.premiumTermsURL)
	rows = append(rows, premiumBackRow(premiumCBMain))
	return t.reply(premiumKeyboard(rows...))
}

func (s *Service) premiumGiftPage() botReply {
	var t premiumText
	t.bold("🎁 Gift Premium")
	t.plain("\n\n" + premiumBotGiftText())
	return t.reply(premiumKeyboard(premiumBackRow(premiumCBMain)))
}

func (s *Service) premiumStarsPage(ctx context.Context, userID int64) botReply {
	acc := s.premiumAccount(ctx, userID)
	stars := branding.StarsName()
	var t premiumText
	t.bold("⭐ " + stars)
	t.plain("\n\n")
	if acc.hasBalance {
		t.plain("Your balance: ")
		t.bold(strconv.FormatInt(acc.balance, 10))
		t.plain(" " + stars + ".\n\n")
	}
	if acc.hasPaid {
		t.plain("Bought " + stars + " left for Premium and usernames: ")
		t.bold(strconv.FormatInt(acc.paid, 10))
		t.plain(".\n\n" + paidOnlyNote)
	} else {
		t.plain(stars + " pay for Premium and gifts.")
	}
	rows := make([][]domain.MarkupButton, 0, 3)
	if s.cryptoPayOpen() {
		t.plain("\n\nBuy more with crypto: tap ")
		t.bold("Buy " + premiumStarsShort())
		t.plain(".")
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton("⭐ Buy "+premiumStarsShort(), premiumCBCrypto)})
	}
	if s.premiumClaimEnabled() {
		t.plain("\n\nYou can also claim ")
		t.bold(fmt.Sprintf("%d free %s", s.starsMonthlyClaim, premiumStarsShort()))
		t.plain(" " + premiumClaimPeriod(s.starsMonthlyClaimCooldown) + ".")
		rows = append(rows, []domain.MarkupButton{premiumCallbackButton(
			fmt.Sprintf("🎁 Claim %d %s", s.starsMonthlyClaim, premiumStarsShort()), premiumCBClaim)})
	}
	rows = append(rows, premiumBackRow(premiumCBMain))
	return t.reply(premiumKeyboard(rows...))
}

func premiumClaimPeriod(cooldown time.Duration) string {
	days := int(cooldown / (24 * time.Hour))
	switch {
	case days <= 0:
		return "from time to time"
	case days == 1:
		return "once a day"
	case days == 30 || days == 31:
		return "once a month"
	default:
		return fmt.Sprintf("once every %d days", days)
	}
}

// premiumClaimPage performs the claim (the same logic and anti-abuse wording
// as /claim) and shows the outcome.
func (s *Service) premiumClaimPage(ctx context.Context, userID int64) botReply {
	var t premiumText
	t.bold("🎁 Free " + premiumStarsShort())
	t.plain("\n\n" + s.premiumBotClaimText(ctx, userID))
	return t.reply(premiumKeyboard(premiumBackRow(premiumCBStars)))
}

func (s *Service) premiumHistoryPage(ctx context.Context, userID int64) botReply {
	var t premiumText
	t.bold("📜 History")
	t.plain("\n\n" + s.premiumBotHistoryText(ctx, userID))
	return t.reply(premiumKeyboard(premiumBackRow(premiumCBMain)))
}

func (s *Service) premiumAboutPage() botReply {
	var t premiumText
	t.bold("ℹ️ About")
	t.plain("\n\n" + premiumBotHelpText())
	t.plain("\n\n")
	t.italic("Premium and " + premiumStarsShort() + " are local to this " + branding.ProductName() + " server.")
	if s.starsTermsURL != "" && s.premiumTermsURL != "" {
		t.plain("\n\nTerms: ")
		t.link(branding.StarsName()+" terms", s.starsTermsURL)
		t.plain(" · ")
		t.link(branding.PremiumName()+" terms", s.premiumTermsURL)
	}
	return t.reply(premiumKeyboard(premiumBackRow(premiumCBMain)))
}

// ---------------------------------------------------------------------------
// Callbacks
// ---------------------------------------------------------------------------

// onPremiumCallback answers one tap on a @premiumbot menu button: it renders
// the target page and edits the tapped message in place (or posts a new menu
// message when that is not possible). Every tap is answered, so no client is
// left waiting for the callback timeout.
func (s *Service) onPremiumCallback(ctx context.Context, query domain.BotCallbackQuery) (domain.BotCallbackAnswer, bool, error) {
	userID := query.UserID
	if strings.HasPrefix(string(query.Data), premiumCBCryptoCheck) {
		// Outside the reply lock: see onPremiumCryptoCheck.
		return s.onPremiumCryptoCheck(ctx, query)
	}
	mu := s.serviceBotReplyLock(domain.PremiumBotUserID, userID)
	mu.Lock()
	defer mu.Unlock()

	if allowed, retryAfter := s.allowPremiumMenu(ctx, userID); !allowed {
		return domain.BotCallbackAnswer{Message: verifyFloodText(retryAfter)}, true, nil
	}
	// The page is written on a context detached from the caller's RPC: the
	// answer unblocks the click, and the edit must survive the client hanging
	// up immediately afterwards.
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	data := string(query.Data)
	var answer domain.BotCallbackAnswer
	var page botReply
	if data != premiumCBNoop && data != premiumCBUsernameFind {
		// Any other tap leaves the "send me a username" step.
		s.clearPremiumState(sendCtx, userID)
	}
	switch {
	case data == premiumCBNoop:
		return domain.BotCallbackAnswer{}, true, nil
	case data == premiumCBUsernames || strings.HasPrefix(data, premiumCBUsernames+":"):
		answer, page = s.onPremiumUsernameCallback(sendCtx, query, data)
	case data == premiumCBMain:
		page = s.premiumMainMenu(sendCtx, userID)
	case data == premiumCBStatus:
		page = s.premiumStatusPage(sendCtx, userID)
	case data == premiumCBBuy:
		page = s.premiumBuyPage(sendCtx)
	case strings.HasPrefix(data, premiumCBInvoice):
		return s.onPremiumInvoiceTap(sendCtx, query, strings.TrimPrefix(data, premiumCBInvoice)), true, nil
	case data == premiumCBGift:
		page = s.premiumGiftPage()
	case data == premiumCBStars:
		page = s.premiumStarsPage(sendCtx, userID)
	case data == premiumCBClaim:
		page = s.premiumClaimPage(sendCtx, userID)
	case data == premiumCBHistory:
		page = s.premiumHistoryPage(sendCtx, userID)
	case data == premiumCBAbout:
		page = s.premiumAboutPage()
	case data == premiumCBCrypto || strings.HasPrefix(data, premiumCBCrypto+":"):
		var show bool
		answer, page, show = s.onPremiumCryptoCallback(sendCtx, query, data)
		if !show {
			return answer, true, nil
		}
	default:
		// A button of an older menu layout (another version segment, a page
		// that no longer exists) or data nobody rendered: refresh the menu.
		answer = domain.BotCallbackAnswer{Message: premiumStaleButtonText}
		page = s.premiumMainMenu(sendCtx, userID)
	}
	s.showPremiumPage(sendCtx, userID, query.MessageID, page)
	return answer, true, nil
}

// onPremiumInvoiceTap posts the invoice of the tapped plan as a new message;
// the menu itself stays as it is.
func (s *Service) onPremiumInvoiceTap(ctx context.Context, query domain.BotCallbackQuery, arg string) domain.BotCallbackAnswer {
	months, err := strconv.Atoi(arg)
	if err == nil && months > 0 {
		for _, plan := range s.premiumPlans(ctx) {
			if plan.Months != months {
				continue
			}
			if _, ok := s.sendServiceBotReplyResult(ctx, domain.PremiumBotUserID, query.UserID, premiumBotInvoice(plan)); !ok {
				return domain.BotCallbackAnswer{Message: "Could not send the invoice right now. Please try again later."}
			}
			return domain.BotCallbackAnswer{Message: premiumInvoiceSentText}
		}
	}
	// The plan was disabled or repriced away since the list was rendered.
	s.showPremiumPage(ctx, query.UserID, query.MessageID, s.premiumBuyPage(ctx))
	return domain.BotCallbackAnswer{Message: "This plan is no longer available. Here are the current plans."}
}

func (s *Service) allowPremiumMenu(ctx context.Context, userID int64) (bool, int) {
	return s.allowServiceBotMenu(ctx, domain.PremiumBotUserID, userID)
}

// showPremiumPage edits @premiumbot's menu message msgID to page, or posts
// page as a new message when that is not possible (showServiceBotMenuPage).
func (s *Service) showPremiumPage(ctx context.Context, userID int64, msgID int, page botReply) {
	s.showServiceBotMenuPage(ctx, domain.PremiumBotUserID, userID, msgID, page)
}
