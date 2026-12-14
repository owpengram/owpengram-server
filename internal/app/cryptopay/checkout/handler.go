// Package checkout serves the crypto checkout page the apps open from their
// own "Top Up Balance" / "Gift Stars" screens (payments.getPaymentForm
// answers a payment form whose URL is <checkout origin>/pay/<token>; the
// public link listener and the MTProto/web client port both serve it).
//
// The token is the only key: 32 random bytes, stored as a SHA-256 digest
// and bound by the server to the buying account, the package and the
// payment form (app/cryptopay checkout.go). The page lets the user pick a
// coin, shows the amount, the address and a QR code, follows the payment
// live and, once the Stars are credited, posts payment_form_submit to the
// app with {"type":"owpengram_crypto","checkout":<token>} as credentials;
// payments.sendPaymentForm then checks them against the account and form.
//
//	GET  /pay/<token>          the page
//	GET  /pay/<token>/done     NOWPayments' return page (see below); its
//	                           ?NP_id=<payment id> is checked with the API
//	                           and settles the invoice (no IPN needed)
//	GET  /pay/<token>/state    JSON: package, coins, current invoice
//	POST /pay/<token>/invoice  {"coin":"sepolia:ETH"}: the invoice in a coin
//	POST /pay/<token>/check    look at the chain now (?NP_id= as above)
//	GET  /pay/static/<file>    the page's script and style
//	POST /pay/nowpayments/ipn  NOWPayments' signed payment notifications
//
// When the receiver's app checkouts are paid through NOWPayments
// (State.Provider "nowpayments"), GET /pay/<token> is only the hand-off:
// a blank page that posts the credentials to the app at once (the apps
// need that step before Pay). The app's Pay then gets
// payments.paymentVerificationNeeded with NOWPayments' hosted invoice page
// (rpc sendCryptoStarsForm), which every app opens as the verification
// page, and NOWPayments returns to /pay/<token>/done. That page waits for
// the credit and tells the app it is done: Desktop and iOS close their
// verification page on a t.me navigation, Web K on web_app_open_tg_link,
// and Android on the payment receipt message from @premiumbot (so on
// Android the page only waits). The full page (POST /invoice
// {"coin":"nowpayments"} opening the hosted page from here) stays for a
// checkout that already has a server-wallet invoice.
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
	"strings"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/app/cryptopay"
	"telesrv/internal/app/cryptopay/hdkey"
	"telesrv/internal/app/cryptopay/nowpayments"
	"telesrv/internal/branding"
	"telesrv/internal/domain"
)

// PathPrefix is where the handler is mounted.
const PathPrefix = "/pay/"

const staticPrefix = PathPrefix + "static/"

//go:embed assets
var assetsFS embed.FS

// Service is the crypto payment receiver (*cryptopay.Service).
type Service interface {
	Enabled() bool
	Coins() []cryptopay.Coin
	Checkout(ctx context.Context, token string) (domain.CryptoCheckout, error)
	CheckoutInvoices(ctx context.Context, c domain.CryptoCheckout) ([]domain.CryptoInvoice, error)
	CheckoutInvoice(ctx context.Context, token, coinKey string) (domain.CryptoInvoice, error)
	CheckoutCheckNow(ctx context.Context, token string) (domain.CryptoInvoice, error)
	View(ctx context.Context, inv domain.CryptoInvoice) (cryptopay.InvoiceView, error)
}

// ProviderService is the hosted-provider side of the receiver
// (*cryptopay.Service): which provider app checkouts use, and the
// NOWPayments IPN. A Service without it is the server wallet only.
type ProviderService interface {
	CheckoutProvider() string
	HandleNowPaymentsIPN(ctx context.Context, body []byte, signature string) error
}

var _ ProviderService = (*cryptopay.Service)(nil)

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

func (h *Handler) provider() ProviderService {
	p, _ := h.cfg.Service.(ProviderService)
	return p
}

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
	h.pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; " +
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
		page := h.page
		if h.providerHandoff(r.Context(), token) {
			page = h.handoff
		}
		h.servePage(w, r, page)
	case action == "done" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		h.providerReturnAsync(r, token)
		h.servePage(w, r, h.done)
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
}

// providerHandoff: the checkout is paid on NOWPayments after the app's Pay
// (see the package doc), so its page only hands the credentials over. A
// checkout that already has a server-wallet invoice keeps the full page.
func (h *Handler) providerHandoff(ctx context.Context, token string) bool {
	ps := h.provider()
	if ps == nil || ps.CheckoutProvider() != cryptopay.ProviderNowPayments {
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
	// While NOWPayments takes the checkouts the server wallet is not
	// offered: an unpaid server-wallet invoice of the checkout (from before
	// the switch) is left aside, and only a credited one keeps the full page
	// (it shows the paid state).
	for _, inv := range invs {
		if inv.Provider == "" && inv.Status.Credited() {
			return false
		}
	}
	return true
}

// providerInvoices leaves out the unpaid server-wallet invoices while
// NOWPayments takes the checkouts (providerHandoff).
func providerInvoices(invs []domain.CryptoInvoice) []domain.CryptoInvoice {
	out := make([]domain.CryptoInvoice, 0, len(invs))
	for _, inv := range invs {
		if inv.Provider != "" || inv.Status.Credited() {
			out = append(out, inv)
		}
	}
	return out
}

func (h *Handler) servePage(w http.ResponseWriter, r *http.Request, page *template.Template) {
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
	if err := page.Execute(w, pageData{App: h.cfg.AppName, StarsName: branding.StarsName(), Bot: domain.PremiumBotUser().Username}); err != nil {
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
	ps := h.provider()
	if h.cfg.Service == nil || ps == nil {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxIPNBody+1))
	if err != nil || len(body) > maxIPNBody {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	err = ps.HandleNowPaymentsIPN(r.Context(), body, r.Header.Get(nowpayments.SignatureHeader))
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

// CoinView is a coin the page offers.
type CoinView struct {
	Key     string `json:"key"`
	Symbol  string `json:"symbol"`
	Chain   string `json:"chain"`
	Testnet bool   `json:"testnet"`
}

// InvoiceView is the invoice the page shows.
type InvoiceView struct {
	Coin          string `json:"coin"`
	Symbol        string `json:"symbol"`
	Chain         string `json:"chain"`
	Testnet       bool   `json:"testnet"`
	Amount        string `json:"amount"`
	Received      string `json:"received,omitempty"`
	Remaining     string `json:"remaining,omitempty"`
	Address       string `json:"address"`
	PaymentURI    string `json:"payment_uri,omitempty"`
	QR            string `json:"qr,omitempty"` // data: URL of an SVG
	Status        string `json:"status"`
	Confirmations int64  `json:"confirmations"`
	Required      int    `json:"required"`
	ExpiresAt     int64  `json:"expires_at"`
	TxURL         string `json:"tx_url,omitempty"`
	Credited      bool   `json:"credited"`
	// Provider invoices (NOWPayments): the hosted page, and what the buyer
	// paid there.
	Provider       string `json:"provider,omitempty"`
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
	Coins   []CoinView   `json:"coins"`
	Invoice *InvoiceView `json:"invoice,omitempty"`
	// Paid: the Stars are credited; the page submits the form.
	Paid bool `json:"paid"`
	// Invoices is how many invoices the checkout made; Max is the limit.
	Invoices int `json:"invoices"`
	Max      int `json:"max"`
	// Provider is the hosted provider the checkout is paid through
	// ("nowpayments"; "" = the coins above, on the server wallet).
	Provider string `json:"provider,omitempty"`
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
		writeJSON(w, http.StatusServiceUnavailable, apiError{"DISABLED", "Crypto payments are turned off on this server right now."})
	case errors.Is(err, cryptopay.ErrUnknownCoin):
		writeJSON(w, http.StatusBadRequest, apiError{"UNKNOWN_COIN", "This coin is not accepted."})
	case errors.Is(err, cryptopay.ErrTooManyOpenInvoices):
		writeJSON(w, http.StatusTooManyRequests, apiError{"TOO_MANY_INVOICES", "Too many payment addresses for this purchase. Close the page and start again."})
	case errors.Is(err, cryptopay.ErrCheckoutPackageGone):
		writeJSON(w, http.StatusConflict, apiError{"PACKAGE_GONE", cryptopay.ErrCheckoutPackageGone.Error()})
	case errors.Is(err, cryptopay.ErrChainUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, apiError{"CHAIN_UNAVAILABLE", "The network is not reachable right now. Try again in a minute."})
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
	st := State{Stars: c.Stars, USD: cryptopay.FormatUSD(c.USDCents), Gift: c.RecipientUserID > 0, Coins: []CoinView{},
		Max: cryptopay.MaxCheckoutInvoices}
	if ps := h.provider(); ps != nil {
		st.Provider = ps.CheckoutProvider()
	}
	if svc.Enabled() && st.Provider == "" {
		for _, coin := range svc.Coins() {
			st.Coins = append(st.Coins, CoinView{Key: coin.Asset.Key(), Symbol: coin.Asset.Symbol, Chain: coin.Chain.Name, Testnet: coin.Chain.Testnet})
		}
	}
	invs, err := svc.CheckoutInvoices(ctx, c)
	if err != nil {
		return State{}, err
	}
	st.Invoices = len(invs)
	if st.Provider != "" {
		invs = providerInvoices(invs)
	}
	inv, ok := cryptopay.CheckoutCurrent(invs)
	if !ok {
		return st, nil
	}
	view, err := h.invoiceView(ctx, inv)
	if err != nil {
		return State{}, err
	}
	st.Invoice = view
	st.Paid = inv.Status.Credited() && inv.StarsCredited > 0
	return st, nil
}

func (h *Handler) invoiceView(ctx context.Context, inv domain.CryptoInvoice) (*InvoiceView, error) {
	if inv.Provider != "" {
		return &InvoiceView{
			Coin: inv.Provider, Symbol: "USD", Chain: inv.Provider, Testnet: inv.ProviderSandbox,
			Amount: cryptopay.FormatUSD(inv.USDCents), Status: string(inv.Status), ExpiresAt: inv.ExpiresAt.Unix(),
			Credited: inv.Status.Credited(), Provider: inv.Provider, PayURL: inv.ProviderURL,
			ProviderStatus: inv.ProviderStatus, PayCurrency: strings.ToUpper(inv.PayCurrency), ActuallyPaid: inv.ActuallyPaid,
		}, nil
	}
	out := &InvoiceView{
		Coin: inv.Chain + ":" + inv.Asset, Symbol: inv.Asset, Chain: inv.Chain, Address: displayAddress(inv.Address),
		Amount: cryptopay.FormatRaw(inv.AmountRaw, inv.Decimals), Status: string(inv.Status),
		Required: inv.Confirmations, ExpiresAt: inv.ExpiresAt.Unix(), Credited: inv.Status.Credited(),
	}
	// Without the receiver running (crypto turned off since) the page still
	// shows the stored invoice.
	if v, err := h.cfg.Service.View(ctx, inv); err == nil {
		out.Chain, out.Testnet = v.ChainName, v.Testnet
		out.Received, out.Remaining = v.Received, v.Remaining
		out.PaymentURI, out.TxURL = v.PaymentURI, v.TxURL
		out.Confirmations = v.Confirmations
	} else if !errors.Is(err, cryptopay.ErrDisabled) {
		return nil, err
	}
	if out.Received == "0" {
		out.Received = ""
	}
	qrText := out.PaymentURI
	if qrText == "" {
		qrText = inv.Address
	}
	if svg, err := cryptopay.QRCodeSVG(qrText); err == nil {
		out.QR = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
	}
	return out, nil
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
		writeJSON(w, http.StatusBadRequest, apiError{"BAD_REQUEST", "Choose a coin."})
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
		!errors.Is(err, cryptopay.ErrChainUnavailable) && !errors.Is(err, domain.ErrCryptoInvoiceNotFound) && !errors.Is(err, cryptopay.ErrDisabled) {
		h.writeErr(w, err)
		return
	}
	h.serveState(w, r, token)
}

// displayAddress shows an EVM deposit address (stored lower-case) with its
// EIP-55 checksum, so a wallet that checks it can.
func displayAddress(addr string) string {
	if len(addr) == 42 && strings.HasPrefix(addr, "0x") {
		return hdkey.ChecksumAddress(addr)
	}
	return addr
}
