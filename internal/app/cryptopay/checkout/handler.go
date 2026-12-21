// Package checkout serves the crypto checkout page the apps open from their
// own "Top Up Balance" / "Gift Stars" screens (payments.getPaymentForm
// answers a payment form whose URL is <checkout origin>/pay/<token>; the
// public link listener and the MTProto/web client port both serve it).
//
// The token is the only key: 32 random bytes, stored as a SHA-256 digest
// and bound by the server to the buying account, the package and the
// payment form (app/cryptopay checkout.go). Once the Stars are credited the
// app gets payment_form_submit with
// {"type":"owpengram_crypto","checkout":<token>} as credentials;
// payments.sendPaymentForm then checks them against the account and form.
//
//	GET  /pay/<token>          the hand-off page (or the full page, below)
//	GET  /pay/<token>/done     NOWPayments' return page (see below); its
//	                           ?NP_id=<payment id> is checked with the API
//	                           and settles the invoice (no IPN needed)
//	GET  /pay/<token>/state    JSON: package, current invoice
//	POST /pay/<token>/invoice  {"coin":"nowpayments"}: the NOWPayments invoice
//	POST /pay/<token>/check    check the payment now (?NP_id= as above)
//	GET  /pay/static/<file>    the pages' scripts and style
//	POST /pay/nowpayments/ipn  NOWPayments' signed payment notifications
//
// Every checkout is paid through a hosted payment provider (cryptopay
// methods.go; State.Methods are the ones switched on). GET /pay/<token> is
// the hand-off: with one method a blank page that posts the credentials to
// the app at once (the apps need that step before Pay), with several a
// "Choose how to pay" list whose choice goes into the credentials
// ("method"). The app's Pay then gets payments.paymentVerificationNeeded
// with the provider's hosted invoice page (rpc sendCryptoStarsForm), which
// every app opens as the verification page, and the provider returns to
// /pay/<token>/done. That page waits for the credit and tells the app it is
// done: Desktop and iOS close their verification page on a t.me
// navigation, Web K on web_app_open_tg_link, and Android on the payment
// receipt message from @premiumbot (so on Android the page only waits). The
// full page (it can open the hosted page itself, POST /invoice
// {"coin":<method>}) is served while no provider takes payments ("Payments
// are not available on this server") and for a checkout credited through
// the removed server wallet (its paid state).
package checkout

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// PathPrefix is where the handler is mounted.
const PathPrefix = "/pay/"

const staticPrefix = PathPrefix + "static/"

//go:embed assets
var assetsFS embed.FS

// Service is crypto payments (*cryptopay.Service): the checkouts, which
// provider takes them ("" = crypto payments are off) and the NOWPayments
// IPN.
type Service interface {
	Checkout(ctx context.Context, token string) (domain.CryptoCheckout, error)
	CheckoutInvoices(ctx context.Context, c domain.CryptoCheckout) ([]domain.CryptoInvoice, error)
	CheckoutInvoice(ctx context.Context, token, coinKey string) (domain.CryptoInvoice, error)
	CheckoutCheckNow(ctx context.Context, token string) (domain.CryptoInvoice, error)
	CheckoutProvider() string
	// CheckoutMethods are the methods on offer (empty = payments are not
	// available on this server).
	CheckoutMethods() []cryptopay.CheckoutMethod
	HandleNowPaymentsIPN(ctx context.Context, body []byte, signature string) error
}

var _ Service = (*cryptopay.Service)(nil)

// ProviderReturnService takes the payment id NOWPayments appends to the
// return URLs (?NP_id=<payment id>): the receiver reads the payment from
// the API and settles the checkout's invoice when it is one of its payments
// (cryptopay.Service.CheckoutProviderReturn). Without it a payment whose IPN
// never arrives is not found.
type ProviderReturnService interface {
	CheckoutProviderReturn(ctx context.Context, token, paymentID string) (domain.CryptoInvoice, error)
}

var _ ProviderReturnService = (*cryptopay.Service)(nil)

// providerReturnParam is the query parameter NOWPayments adds to the
// success, cancel and partially-paid URLs.
const providerReturnParam = "NP_id"

// providerReturnTimeout bounds one return-URL payment check.
const providerReturnTimeout = 30 * time.Second

// returnPaymentID is the payment id the request's return URL carries ("" =
// none).
func returnPaymentID(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get(providerReturnParam))
}

// providerReturn checks the payment id npID from a return URL
// (synchronously; errors are logged, never shown: the page's state says
// what happened).
func (h *Handler) providerReturn(ctx context.Context, token, npID string) {
	rs, ok := h.cfg.Service.(ProviderReturnService)
	if npID == "" || !ok {
		return
	}
	if _, err := rs.CheckoutProviderReturn(ctx, token, npID); err != nil && !errors.Is(err, domain.ErrCryptoCheckoutNotFound) {
		h.cfg.Logger.Info("checkout: NOWPayments return URL payment check", zap.String("payment_id", npID), zap.Error(err))
	}
}

// providerReturnAsync is providerReturn for a page load: the page is served
// at once and polls its state, which shows the credit once it settles.
func (h *Handler) providerReturnAsync(r *http.Request, token string) {
	npID := returnPaymentID(r)
	if _, ok := h.cfg.Service.(ProviderReturnService); npID == "" || !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), providerReturnTimeout)
	go func() {
		defer cancel()
		h.providerReturn(ctx, token, npID)
	}()
}

// maxIPNBody bounds an IPN body.
const maxIPNBody = 64 << 10

// Config configures the handler.
type Config struct {
	Service Service
	// AppName names the product on the page (default: the brand's).
	AppName string
	// FrameAncestors are the origins allowed to frame the page (the web
	// client); the apps' own WebViews are not framing.
	FrameAncestors []string
	Logger         *zap.Logger
}

// Handler serves PathPrefix.
type Handler struct {
	cfg     Config
	page    *template.Template
	handoff *template.Template
	done    *template.Template
	static  map[string]staticAsset
	pageCSP string
}

type staticAsset struct {
	body        []byte
	contentType string
	version     string
}

// NewHandler builds the handler. A nil Service serves "not found".
func NewHandler(cfg Config) *Handler {
	if cfg.Logger == nil {
		cfg.Logger = zap.NewNop()
	}
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = branding.ProductName()
	}
	h := &Handler{cfg: cfg, static: map[string]staticAsset{}}
	for name, ctype := range map[string]string{"checkout.js": "text/javascript; charset=utf-8", "checkout.css": "text/css; charset=utf-8",
		"handoff.js": "text/javascript; charset=utf-8", "done.js": "text/javascript; charset=utf-8"} {
		body, err := assetsFS.ReadFile("assets/" + name)
		if err != nil {
			panic("checkout: embedded asset missing: " + name)
		}
		sum := sha256.Sum256(body)
		h.static[name] = staticAsset{body: body, contentType: ctype, version: hex.EncodeToString(sum[:6])}
	}
	h.page = template.Must(template.New("checkout.html").Funcs(template.FuncMap{"static": h.staticURL}).
		ParseFS(assetsFS, "assets/checkout.html"))
	h.handoff = template.Must(template.New("handoff.html").Funcs(template.FuncMap{"static": h.staticURL}).
		ParseFS(assetsFS, "assets/handoff.html"))
	h.done = template.Must(template.New("done.html").Funcs(template.FuncMap{"static": h.staticURL}).
		ParseFS(assetsFS, "assets/done.html"))
	ancestors := "'self'"
	for _, origin := range cfg.FrameAncestors {
		ancestors += " " + origin
	}
	h.pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors " + ancestors
	return h
}

func (h *Handler) staticURL(name string) string {
	return staticPrefix + name + "?v=" + h.static[name].version
}

// ServeHTTP routes PathPrefix.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if strings.HasPrefix(p, staticPrefix) {
		h.serveStatic(w, r, strings.TrimPrefix(p, staticPrefix))
		return
	}
	if p == cryptopay.NowPaymentsIPNPath {
		h.serveNowPaymentsIPN(w, r)
		return
	}
	rest := strings.TrimPrefix(p, PathPrefix)
	token, action, _ := strings.Cut(rest, "/")
	if !validToken(token) || h.cfg.Service == nil {
		apiHeaders(w)
		http.NotFound(w, r)
		return
	}
	switch {
	case action == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		h.providerReturnAsync(r, token)
		data := h.pageData(r.Context(), token)
		page := h.page
		if h.providerHandoff(r.Context(), token, data.Methods) {
			page = h.handoff
		}
		h.servePage(w, r, page, data)
	case action == "done" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		h.providerReturnAsync(r, token)
		h.servePage(w, r, h.done, h.pageData(r.Context(), token))
	case action == "state" && r.Method == http.MethodGet:
		h.serveState(w, r, token)
	case action == "invoice" && r.Method == http.MethodPost:
		h.serveInvoice(w, r, token)
	case action == "check" && r.Method == http.MethodPost:
		h.serveCheck(w, r, token)
	case action == "" || action == "done" || action == "state" || action == "invoice" || action == "check":
		apiHeaders(w)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	default:
		apiHeaders(w)
		http.NotFound(w, r)
	}
}

// validToken: 43 base64url characters (32 bytes).
func validToken(token string) bool {
	if len(token) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(raw) == 32
}

type pageData struct {
	App       string
	StarsName string
	Bot       string // the payment form's bot (t.me/<Bot> ends an app's verification page)
	// The purchase ("" when the checkout is not found) and the methods on
	// offer; Method is the only one when there is exactly one.
	Stars   string
	USD     string
	Gift    bool
	Methods []cryptopay.CheckoutMethod
	Method  *cryptopay.CheckoutMethod
}

// pageData is what the pages show: the purchase and the methods on offer.
func (h *Handler) pageData(ctx context.Context, token string) pageData {
	d := pageData{App: h.cfg.AppName, StarsName: branding.StarsName(), Bot: domain.PremiumBotUser().Username,
		Methods: h.cfg.Service.CheckoutMethods()}
	if len(d.Methods) == 1 {
		d.Method = &d.Methods[0]
	}
	if c, err := h.cfg.Service.Checkout(ctx, token); err == nil {
		d.Stars, d.USD, d.Gift = formatCount(c.Stars), cryptopay.FormatUSD(c.USDCents), c.RecipientUserID > 0
	}
	return d
}

// formatCount groups thousands with commas ("2,500").
func formatCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 || len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// providerHandoff: the checkout is paid on a provider's page after the
// app's Pay (see the package doc), so its page only hands the credentials
// over (after the buyer chose the method, when there are several). A
// checkout credited through the removed server wallet keeps the full page,
// and so does a server where no provider takes payments.
func (h *Handler) providerHandoff(ctx context.Context, token string, methods []cryptopay.CheckoutMethod) bool {
	if len(methods) == 0 {
		return false
	}
	c, err := h.cfg.Service.Checkout(ctx, token)
	if err != nil {
		return false
	}
	invs, err := h.cfg.Service.CheckoutInvoices(ctx, c)
	if err != nil {
		return false
	}
	// An unpaid invoice of the removed server wallet is left aside; only a
	// credited one keeps the full page (it shows the paid state).
	for _, inv := range invs {
		if inv.Provider == "" && inv.Status.Credited() {
			return false
		}
	}
	return true
}

// providerInvoices leaves out the unpaid invoices of the removed server
// wallet: nothing can pay them any more.
func providerInvoices(invs []domain.CryptoInvoice) []domain.CryptoInvoice {
	out := make([]domain.CryptoInvoice, 0, len(invs))
	for _, inv := range invs {
		if inv.Provider != "" || inv.Status.Credited() {
			out = append(out, inv)
		}
	}
	return out
}

func (h *Handler) servePage(w http.ResponseWriter, r *http.Request, page *template.Template, data pageData) {
	hdr := w.Header()
	// No X-Frame-Options: it cannot name the web client's origin; CSP
	// frame-ancestors limits framing to this origin and the web client.
	hdr.Set("Content-Security-Policy", h.pageCSP)
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	if err := page.Execute(w, data); err != nil {
		h.cfg.Logger.Warn("checkout page", zap.Error(err))
	}
}

func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request, name string) {
	apiHeaders(w)
	asset, ok := h.static[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", asset.contentType)
	if r.URL.Query().Get("v") == asset.version {
		hdr.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		hdr.Set("Cache-Control", "public, max-age=300")
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(asset.body)
}

func apiHeaders(w http.ResponseWriter) {
	hdr := w.Header()
	hdr.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("Cache-Control", "no-store")
}

// serveNowPaymentsIPN takes a NOWPayments IPN: 200 once processed (or not
// ours), 401 for a missing or bad signature, 503 when not configured or on
// a temporary failure (NOWPayments retries).
func (h *Handler) serveNowPaymentsIPN(w http.ResponseWriter, r *http.Request) {
	apiHeaders(w)
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.cfg.Service == nil {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxIPNBody+1))
	if err != nil || len(body) > maxIPNBody {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	err = h.cfg.Service.HandleNowPaymentsIPN(r.Context(), body, r.Header.Get(nowpayments.SignatureHeader))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case errors.Is(err, nowpayments.ErrBadSignature):
		writeJSON(w, http.StatusUnauthorized, apiError{"BAD_SIGNATURE", "invalid signature"})
	case errors.Is(err, cryptopay.ErrIPNNotConfigured):
		writeJSON(w, http.StatusServiceUnavailable, apiError{"NOT_CONFIGURED", "not configured"})
	default:
		h.cfg.Logger.Warn("NOWPayments IPN", zap.Error(err))
		writeJSON(w, http.StatusServiceUnavailable, apiError{"RETRY", "try again later"})
	}
}

// InvoiceView is the invoice the page shows.
type InvoiceView struct {
	Coin      string `json:"coin"`
	Symbol    string `json:"symbol"`
	Chain     string `json:"chain"`
	Testnet   bool   `json:"testnet"`
	Amount    string `json:"amount"`
	Status    string `json:"status"`
	ExpiresAt int64  `json:"expires_at"`
	// TxURL: the transaction of a credited server-wallet invoice.
	TxURL    string `json:"tx_url,omitempty"`
	Credited bool   `json:"credited"`
	// Provider invoices: the provider (id and name), its hosted page, and
	// what the buyer paid there.
	Provider       string `json:"provider,omitempty"`
	ProviderName   string `json:"provider_name,omitempty"`
	PayURL         string `json:"pay_url,omitempty"`
	ProviderStatus string `json:"provider_status,omitempty"`
	PayCurrency    string `json:"pay_currency,omitempty"`
	ActuallyPaid   string `json:"actually_paid,omitempty"`
}

// State is GET /pay/<token>/state.
type State struct {
	Stars   int64        `json:"stars"`
	USD     string       `json:"usd"`
	Gift    bool         `json:"gift"`
	Invoice *InvoiceView `json:"invoice,omitempty"`
	// Paid: the Stars are credited; the page submits the form.
	Paid bool `json:"paid"`
	// Invoices is how many invoices the checkout made; Max is the limit.
	Invoices int `json:"invoices"`
	Max      int `json:"max"`
	// Provider is the default method ("nowpayments"; "" = payments are not
	// available); Methods are every method on offer, in order.
	Provider string                     `json:"provider,omitempty"`
	Methods  []cryptopay.CheckoutMethod `json:"methods"`
}

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	apiHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrCryptoCheckoutNotFound):
		writeJSON(w, http.StatusNotFound, apiError{"CHECKOUT_NOT_FOUND", "This payment page has expired. Close it and choose the package again."})
	case errors.Is(err, cryptopay.ErrDisabled):
		writeJSON(w, http.StatusServiceUnavailable, apiError{"DISABLED", "Payments are not available on this server right now."})
	case errors.Is(err, cryptopay.ErrMethodUnavailable):
		writeJSON(w, http.StatusConflict, apiError{"METHOD_UNAVAILABLE", "This way to pay was just turned off. Close the page and try again."})
	case errors.Is(err, cryptopay.ErrUnknownCoin):
		writeJSON(w, http.StatusBadRequest, apiError{"UNKNOWN_COIN", "This way to pay is not offered here."})
	case errors.Is(err, cryptopay.ErrTooManyOpenInvoices):
		writeJSON(w, http.StatusTooManyRequests, apiError{"TOO_MANY_INVOICES", "Too many payment attempts for this purchase. Close the page and start again."})
	case errors.Is(err, cryptopay.ErrCheckoutPackageGone):
		writeJSON(w, http.StatusConflict, apiError{"PACKAGE_GONE", cryptopay.ErrCheckoutPackageGone.Error()})
	case errors.Is(err, cryptopay.ErrBelowProviderMinimum):
		writeJSON(w, http.StatusConflict, apiError{"BELOW_MINIMUM", "This package costs less than the smallest payment the payment service accepts. Close the page and choose a bigger package."})
	case errors.Is(err, cryptopay.ErrProviderUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, apiError{"PROVIDER_UNAVAILABLE", "The payment service is not reachable right now. Try again in a minute."})
	default:
		h.cfg.Logger.Warn("checkout", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, apiError{"INTERNAL", "Something went wrong. Try again in a minute."})
	}
}

func (h *Handler) state(ctx context.Context, token string) (State, error) {
	svc := h.cfg.Service
	c, err := svc.Checkout(ctx, token)
	if err != nil {
		return State{}, err
	}
	st := State{Stars: c.Stars, USD: cryptopay.FormatUSD(c.USDCents), Gift: c.RecipientUserID > 0,
		Max: cryptopay.MaxCheckoutInvoices, Provider: svc.CheckoutProvider(), Methods: svc.CheckoutMethods()}
	if st.Methods == nil {
		st.Methods = []cryptopay.CheckoutMethod{}
	}
	invs, err := svc.CheckoutInvoices(ctx, c)
	if err != nil {
		return State{}, err
	}
	st.Invoices = len(invs)
	inv, ok := cryptopay.CheckoutCurrent(providerInvoices(invs))
	if !ok {
		return st, nil
	}
	st.Invoice = invoiceView(inv)
	st.Paid = inv.Status.Credited() && inv.StarsCredited > 0
	return st, nil
}

func invoiceView(inv domain.CryptoInvoice) *InvoiceView {
	if inv.Provider != "" {
		return &InvoiceView{
			Coin: inv.Provider, Symbol: "USD", Chain: inv.Provider, Testnet: inv.ProviderSandbox,
			Amount: cryptopay.FormatUSD(inv.USDCents), Status: string(inv.Status), ExpiresAt: inv.ExpiresAt.Unix(),
			Credited: inv.Status.Credited(), Provider: inv.Provider, ProviderName: cryptopay.ProviderName(inv.Provider), PayURL: inv.ProviderURL,
			ProviderStatus: inv.ProviderStatus, PayCurrency: strings.ToUpper(inv.PayCurrency), ActuallyPaid: inv.ActuallyPaid,
		}
	}
	// A credited invoice of the removed server wallet (its paid state).
	out := &InvoiceView{
		Coin: inv.Chain + ":" + inv.Asset, Symbol: inv.Asset, Chain: inv.Chain,
		Amount: cryptopay.FormatRaw(inv.AmountRaw, inv.Decimals), Status: string(inv.Status),
		ExpiresAt: inv.ExpiresAt.Unix(), Credited: inv.Status.Credited(),
	}
	if inv.CreditTxHash != "" && strings.HasPrefix(inv.TxURLTemplate, "https://") {
		out.TxURL = strings.ReplaceAll(inv.TxURLTemplate, "{tx}", inv.CreditTxHash)
	}
	return out
}

func (h *Handler) serveState(w http.ResponseWriter, r *http.Request, token string) {
	st, err := h.state(r.Context(), token)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *Handler) serveInvoice(w http.ResponseWriter, r *http.Request, token string) {
	var req struct {
		Coin string `json:"coin"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || strings.TrimSpace(req.Coin) == "" {
		writeJSON(w, http.StatusBadRequest, apiError{"BAD_REQUEST", "Choose how to pay."})
		return
	}
	if _, err := h.cfg.Service.CheckoutInvoice(r.Context(), token, strings.TrimSpace(req.Coin)); err != nil {
		h.writeErr(w, err)
		return
	}
	h.serveState(w, r, token)
}

func (h *Handler) serveCheck(w http.ResponseWriter, r *http.Request, token string) {
	// The done page forwards NOWPayments' NP_id (the payment id) here.
	if npID := returnPaymentID(r); npID != "" {
		ctx, cancel := context.WithTimeout(r.Context(), providerReturnTimeout)
		h.providerReturn(ctx, token, npID)
		cancel()
	}
	if _, err := h.cfg.Service.CheckoutCheckNow(r.Context(), token); err != nil &&
		!errors.Is(err, domain.ErrCryptoInvoiceNotFound) && !errors.Is(err, cryptopay.ErrDisabled) {
		h.writeErr(w, err)
		return
	}
	h.serveState(w, r, token)
}
